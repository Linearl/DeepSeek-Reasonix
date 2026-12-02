// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1922-cost-readout-contract.test.tsx
//
// tl1922 (Cost-A / Cost-B) cross-surface single-source contract & dual-negation
// acceptance test across all four desktop cost surfaces in the same render frame:
//   ① StatusBar (session cost + turn cost + official balance)
//   ② ContextPanel (session cost card + hover details popover + per-source breakdown)
//   ③ ContextWindowRing (session cost + turn cost + balance + reset refresh leg)
//   ④ TabHoverCard (tabHoverCardModel session cost row)
//
// Scenarios pinned:
//   S1 Production quote (quote.estimated: true, context.estimated: false) <1 & >=1:
//      all four surfaces render byte-identical ≈¥0.0042; stale RPC ¥99.99 never leaks.
//   S2 Authoritative reset zero (CNY & USD):
//      StatusBar = bare ¥0.00 / $0.00, ContextPanel = bare ¥0.00 / $0.00,
//      ContextWindowRing = bare ¥0.00 / $0.00, TabHoverCard cost row disappears.
//      Stale scalar sessionCost prop (¥9.99) never overrides authoritative zero.
//   S3 Turn cost precision + mixed currency bucketing + empty state:
//      <1 shows 4 decimals with ≈ (no 2-decimal truncation); USD+CNY buckets never
//      sum floats together; zero turn cost renders - on StatusBar and hides on Ring.
//   S4 Mixed-currency session (bucketed) & unavailable anti-leak:
//      stale scalar sessionCost (88.88) never leaks to any of the four surfaces.
//   S5 Official real-time balance never carries ≈ on StatusBar or Ring.
//   S6 ContextPanel hover popover displays K5 reconciliation disclosure and
//      per-source costs aligned with ≈ formatting.

import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as typeof globalThis.window;
globalThis.document = dom.window.document;
globalThis.localStorage = dom.window.localStorage;
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
Object.defineProperty(globalThis, "navigator", {
  configurable: true,
  value: { language: "zh-CN", languages: ["zh-CN"], userAgent: "Mozilla/5.0 test-runner" },
});
Object.defineProperty(window, "matchMedia", {
  configurable: true,
  value: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
});
class TestResizeObserver { observe() {} unobserve() {} disconnect() {} }
(globalThis as unknown as { ResizeObserver: unknown }).ResizeObserver = TestResizeObserver;

// Stale RPC snapshot with ¥99.99: neither ContextPanel nor ContextWindowRing may
// read its session cost (tl1729 + tl1922 single-clock rule).
const staleRpcInfo = {
  usedTokens: 1200,
  windowTokens: 8000,
  promptTokens: 900,
  completionTokens: 300,
  totalTokens: 1200,
  reasoningTokens: 0,
  cacheHitTokens: 700,
  cacheMissTokens: 300,
  sessionCacheHitTokens: 700,
  sessionCacheMissTokens: 300,
  sessionCompletionTokens: 300,
  requestCount: 4,
  elapsedMs: 12_000,
  readFiles: [],
  changedFiles: [],
  sessionCost: 99.99,
  sessionCurrency: "CNY",
  sessionCostUsd: 99.99,
  sessionCostComplete: true,
  sources: {
    executor: {
      requestCount: 3,
      promptTokens: 800,
      completionTokens: 200,
      totalTokens: 1000,
      cacheHitTokens: 600,
      cacheMissTokens: 200,
      reasoningTokens: 0,
      sessionCost: 0.003,
      sessionCurrency: "CNY",
    },
    subagent: {
      requestCount: 1,
      promptTokens: 100,
      completionTokens: 100,
      totalTokens: 200,
      cacheHitTokens: 100,
      cacheMissTokens: 100,
      reasoningTokens: 0,
      sessionCost: 0.0012,
      sessionCurrency: "CNY",
    },
  },
};

(dom.window as unknown as { go?: unknown }).go = {
  main: {
    App: new Proxy({}, {
      get: (_target, prop) => () => {
        if (prop === "ContextPanel") return Promise.resolve(staleRpcInfo);
        if (prop === "GetProviderPlanUsage") {
          return Promise.resolve({ supported: false, windows: [], note: "unsupported", queriedAt: 0 });
        }
        return Promise.resolve(null);
      },
    }),
  },
};

const unhandled: unknown[] = [];
process.on("unhandledRejection", (reason) => { unhandled.push(reason); });

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider, useI18n } = await import("../lib/i18n");
const { ContextPanel } = await import("../components/ContextPanel");
const { ContextWindowRing } = await import("../components/ContextWindowRing");
const { StatusBar } = await import("../components/StatusBar");
const { tabHoverCardModel } = await import("../lib/tabHoverCard");
const { initialState, reducer } = await import("../lib/useController");
const { resetQueryCoalescing } = await import("../lib/queryCoalesce");
const { stopPlanUsagePollingForTest } = await import("../store/planUsage");
type BalanceInfo = import("../lib/types").BalanceInfo;
type ContextInfo = import("../lib/types").ContextInfo;
type CostQuote = import("../lib/types").CostQuote;
type TabMeta = import("../lib/types").TabMeta;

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

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

const sampleTab: TabMeta = {
  id: "tab-1",
  scope: "project",
  workspaceRoot: "/workspace/reasonix",
  workspaceName: "reasonix",
  topicId: "topic-1",
  topicTitle: "Cost contract",
  label: "Cost contract",
  mode: "normal",
  active: true,
  cwd: "/workspace/reasonix",
  running: false,
  ready: true,
};

let capturedHoverCost: string | undefined;

function HoverProbe({
  context,
}: {
  context: ContextInfo;
}) {
  const { t, locale } = useI18n();
  const sections = tabHoverCardModel(
    sampleTab,
    {
      context: { used: context.used, window: context.window, compactRatio: context.compactRatio },
      sessionCost: context.sessionCost,
      sessionCurrency: context.sessionCurrency,
      sessionCostQuote: context.sessionCostQuote,
      sessionCostComplete: context.sessionCostComplete,
      estimated: context.estimated,
    },
    t,
    Date.now(),
    locale,
  );
  capturedHoverCost = sections.consumptionRows.find((row) => row.key === "cost")?.value;
  return null;
}

async function mountFourSurfaces(props: {
  context: ContextInfo;
  sessionCost?: number;
  sessionCurrency?: string;
  turnCost?: number;
  turnCostByCurrency?: Record<string, number>;
  balance?: BalanceInfo;
}) {
  resetQueryCoalescing();
  capturedHoverCost = undefined;
  document.body.innerHTML = "<div id=\"root\"></div>";
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <StatusBar
          context={props.context}
          cost={props.sessionCost}
          currency={props.sessionCurrency}
          turnCost={props.turnCost}
          turnCostByCurrency={props.turnCostByCurrency}
          balance={props.balance}
          running={false}
          items={["cost", "turn_cost", "balance"]}
        />
        <ContextPanel
          tabId="tab-1"
          context={props.context}
          sessionCost={props.sessionCost}
          sessionCurrency={props.sessionCurrency}
        />
        <ContextWindowRing
          enabled
          tabId="tab-1"
          context={props.context}
          sessionCost={props.sessionCost}
          currency={props.sessionCurrency}
          turnCost={props.turnCost}
          turnCostByCurrency={props.turnCostByCurrency}
          balance={props.balance}
        />
        <HoverProbe context={props.context} />
      </LocaleProvider>,
    );
    await sleep(60);
  });
  // Open the ring popover so its DOM rows render.
  await act(async () => {
    document.querySelector<HTMLButtonElement>(".context-ring")?.click();
    await sleep(40);
  });
  return root;
}

const statusCostText = () =>
  document.querySelector<HTMLElement>("[data-statusbar-item='cost'] b")?.textContent ?? "";
const statusTurnCostText = () =>
  document.querySelector<HTMLElement>("[data-statusbar-item='turn_cost'] b")?.textContent ?? "";
const statusBalanceText = () =>
  document.querySelector<HTMLElement>("[data-statusbar-item='balance'] b")?.textContent ?? "";
const panelCostText = () =>
  document.querySelector<HTMLElement>(".context-panel__summary-rows .context-panel__mini-stat--interactive strong")?.textContent ?? "";
const ringRowValue = (labelMatches: RegExp) => {
  const row = [...document.querySelectorAll(".context-ring-popover__row")]
    .find((el) => labelMatches.test(el.querySelector(".context-ring-popover__label")?.textContent ?? ""));
  return row?.querySelector(".context-ring-popover__value")?.textContent ?? undefined;
};

console.log("\ntl1922 cross-surface cost readout contract");

// ── S1: Production small quote (estimated: true, context.estimated: false) ──
{
  const smallQuote: CostQuote = {
    original: { amount: "0.0042", currency: "CNY" },
    selected: { amount: "0.0042", currency: "CNY" },
    estimated: true,
    costComplete: true,
    displayComplete: true,
    complete: true,
    displayStatus: "matched",
    aggregateMode: "single_currency",
  };
  const root = await mountFourSurfaces({
    context: {
      used: 1200,
      window: 8000,
      sessionTokens: 1200,
      estimated: false,
      sessionCost: 0.0042,
      sessionCurrency: "CNY",
      sessionCostComplete: true,
      sessionCostQuote: smallQuote,
    },
    sessionCost: 0.0042,
    sessionCurrency: "CNY",
    turnCost: 0.0042,
    turnCostByCurrency: { CNY: 0.0042 },
    balance: { available: true, display: "¥110.00", complete: true },
  });

  const s1Status = statusCostText();
  const s1Panel = panelCostText();
  const s1Ring = ringRowValue(/估算会话费用|Estimated session cost/) ?? "";
  const s1Hover = capturedHoverCost ?? "";
  ok(s1Status === "≈¥0.0042", `S1 StatusBar renders ≈¥0.0042 (${s1Status})`);
  ok(s1Panel === "≈¥0.0042", `S1 ContextPanel renders ≈¥0.0042 (${s1Panel})`);
  ok(s1Ring === "≈¥0.0042", `S1 ContextWindowRing renders ≈¥0.0042 (${s1Ring})`);
  ok(s1Hover === "≈¥0.0042", `S1 TabHoverCard renders ≈¥0.0042 (${s1Hover})`);
  ok(s1Status === s1Panel && s1Panel === s1Ring && s1Ring === s1Hover, "S1 all four surfaces are byte-identical");
  ok(!s1Panel.includes("99.99") && !s1Ring.includes("99.99"), "S1 stale RPC ¥99.99 never leaks into Panel or Ring");

  // S3 single-turn precision (<1 -> 4 decimals with ≈)
  const s1TurnStatus = statusTurnCostText();
  const s1TurnRing = ringRowValue(/本次费用|turn cost/i) ?? "";
  ok(s1TurnStatus === "≈¥0.0042", `S3 StatusBar turn_cost keeps 4 decimals with ≈ (${s1TurnStatus})`);
  ok(s1TurnRing === "≈¥0.0042", `S3 Ring turn_cost matches StatusBar (${s1TurnRing})`);

  // S5 official real-time balance never carries ≈
  const s5StatusBal = statusBalanceText();
  const s5RingBal = ringRowValue(/余额|balance/i) ?? "";
  ok(s5StatusBal === "¥110.00" && !s5StatusBal.includes("≈"), `S5 StatusBar official balance is bare (${s5StatusBal})`);
  ok(s5RingBal === "¥110.00" && !s5RingBal.includes("≈"), `S5 Ring official balance is bare (${s5RingBal})`);

  // S6 K5 reconciliation disclosure + per-source ≈ inside ContextPanel hover popover
  const costStat = document.querySelector<HTMLElement>(".context-panel__mini-stat--interactive");
  await act(async () => {
    costStat?.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true }));
    await sleep(260);
  });
  const popoverText = document.querySelector(".session-cost-popover")?.textContent ?? "";
  ok(popoverText.includes("按本地价表与请求完成时刻估算，非供应商实扣账单"), `S6 popover shows K5 reconciliation disclosure`);
  ok(popoverText.includes("≈¥0.0030") && popoverText.includes("≈¥0.0012"), `S6 popover per-source rows carry ≈ with 4 decimals (${popoverText})`);

  await act(async () => { root.unmount(); });
}

// ── S2: Reset authoritative zero (CNY & USD) — all four surfaces agree ──
{
  const resetZeroCny: CostQuote = {
    original: { amount: "0", currency: "CNY" },
    selected: { amount: "0", currency: "CNY" },
    estimated: true,
    costComplete: true,
    displayComplete: true,
    complete: true,
    displayStatus: "matched",
    aggregateMode: "single_currency",
  };
  const root = await mountFourSurfaces({
    context: {
      used: 1200,
      window: 8000,
      sessionTokens: 1200,
      sessionCost: 0,
      sessionCurrency: "",
      sessionCostComplete: true,
      sessionCostQuote: resetZeroCny,
    },
    // Dual-negation probe: even if stale scalar 9.99 lingered in props,
    // authoritative zero quote must win and render bare ¥0.00.
    sessionCost: 9.99,
    sessionCurrency: "CNY",
    turnCost: 0,
    turnCostByCurrency: {},
  });

  const zStatus = statusCostText();
  const zPanel = panelCostText();
  const zRing = ringRowValue(/估算会话费用|Estimated session cost/) ?? "";
  ok(zStatus === "¥0.00", `S2 CNY reset StatusBar renders bare ¥0.00 (${zStatus})`);
  ok(zPanel === "¥0.00", `S2 CNY reset ContextPanel renders bare ¥0.00 (${zPanel})`);
  ok(zRing === "¥0.00", `S2 CNY reset ContextWindowRing renders bare ¥0.00 (${zRing})`);
  ok(capturedHoverCost === undefined, `S2 CNY reset hides TabHoverCard cost row (${String(capturedHoverCost)})`);
  ok(statusTurnCostText() === "-", `S3 zero turn_cost renders - on StatusBar (${statusTurnCostText()})`);
  ok(ringRowValue(/本次费用|turn cost/i) === undefined, "S3 zero turn_cost hides row on Ring");

  await act(async () => { root.unmount(); });
}

{
  const resetZeroUsd: CostQuote = {
    original: { amount: "0", currency: "USD" },
    selected: { amount: "0", currency: "USD" },
    estimated: true,
    costComplete: true,
    displayComplete: true,
    complete: true,
    displayStatus: "matched",
    aggregateMode: "single_currency",
  };
  const root = await mountFourSurfaces({
    context: {
      used: 1200,
      window: 8000,
      sessionTokens: 1200,
      sessionCost: 0,
      sessionCurrency: "",
      sessionCostComplete: true,
      sessionCostQuote: resetZeroUsd,
    },
    sessionCost: 0,
    sessionCurrency: "USD",
  });

  const zStatus = statusCostText();
  const zPanel = panelCostText();
  const zRing = ringRowValue(/估算会话费用|Estimated session cost/) ?? "";
  ok(zStatus === "$0.00", `S2 USD reset StatusBar renders bare $0.00 (${zStatus})`);
  ok(zPanel === "$0.00", `S2 USD reset ContextPanel renders bare $0.00 (${zPanel})`);
  ok(zRing === "$0.00", `S2 USD reset ContextWindowRing renders bare $0.00 (${zRing})`);
  ok(capturedHoverCost === undefined, "S2 USD reset hides TabHoverCard cost row");

  await act(async () => { root.unmount(); });
}

// ── S3/S4: Mixed-currency session & mixed-currency turn & unavailable anti-leak ──
{
  const bucketedQuote: CostQuote = {
    original: { amount: "0", currency: "" },
    originalTotals: [
      { amount: "0.0123", currency: "USD" },
      { amount: "0.85", currency: "CNY" },
    ],
    estimated: true,
    costComplete: true,
    displayComplete: false,
    complete: false,
    displayStatus: "bucketed",
    aggregateMode: "currency_buckets",
  };
  const root = await mountFourSurfaces({
    context: {
      used: 1200,
      window: 8000,
      sessionTokens: 1200,
      sessionCost: 88.88,
      sessionCurrency: "CNY",
      sessionCostComplete: false,
      sessionCostQuote: bucketedQuote,
    },
    sessionCost: 88.88,
    sessionCurrency: "CNY",
    turnCost: 0.0192,
    turnCostByCurrency: { CNY: 0.0042, USD: 0.015 },
  });

  const bStatus = statusCostText();
  const bPanel = panelCostText();
  const bRing = ringRowValue(/会话费用|Session cost/) ?? "";
  const bHover = capturedHoverCost ?? "";
  ok(bStatus.startsWith("≈") && bStatus.includes("0.0123") && bStatus.includes("0.8500") && !bStatus.includes("多币种"), `S4 StatusBar bucketed omits prefix (${bStatus})`);
  ok(bPanel.startsWith("多币种 ≈") && bPanel.includes("0.0123") && bPanel.includes("0.8500"), `S4 ContextPanel bucketed shows prefix + buckets (${bPanel})`);
  ok(bRing === bPanel && bHover === bPanel, `S4 Ring and TabHoverCard match Panel bucketed (${bRing} | ${bHover})`);
  ok(![bStatus, bPanel, bRing, bHover].some((t) => t.includes("88.88")), "S4 stale scalar 88.88 never leaks on bucketed session");

  const tStatus = statusTurnCostText();
  const tRing = ringRowValue(/本次费用|turn cost/i) ?? "";
  ok(tStatus.includes("0.0042") && tStatus.includes("0.0150") && !tStatus.includes("0.0192"), `S3 StatusBar mixed turn_cost never adds USD+CNY (${tStatus})`);
  ok(tRing.includes("0.0042") && tRing.includes("0.0150") && !tRing.includes("0.0192"), `S3 Ring mixed turn_cost never adds USD+CNY (${tRing})`);

  await act(async () => { root.unmount(); });
}

{
  const root = await mountFourSurfaces({
    context: {
      used: 1200,
      window: 8000,
      sessionTokens: 1200,
      sessionCost: 88.88,
      sessionCurrency: "CNY",
      sessionCostComplete: false,
    },
    sessionCost: 88.88,
    sessionCurrency: "CNY",
  });

  const uStatus = statusCostText();
  const uPanel = panelCostText();
  const uRing = ringRowValue(/估算会话费用|Estimated session cost/) ?? "";
  ok(uStatus === "-", `S4 unavailable StatusBar renders - (${uStatus})`);
  ok(uPanel === "费用不可估算", `S4 unavailable ContextPanel renders 费用不可估算 (${uPanel})`);
  ok(uRing === "费用不可估算", `S4 unavailable Ring renders 费用不可估算 (${uRing})`);
  ok(capturedHoverCost === undefined, "S4 unavailable hides TabHoverCard cost row instead of leaking 88.88");

  await act(async () => { root.unmount(); });
}

// ── S7: useController reducer direct regression pins (reset zero + mixed turnCost) ──
{
  const base = initialState;
  // Start a turn so usage events count toward the active turn.
  let st = { ...base, running: true, turnActive: true, sessionCost: 12.34, sessionCurrency: "CNY" };
  st = reducer(st, {
    type: "event",
    e: {
      kind: "usage",
      usage: {
        promptTokens: 100,
        completionTokens: 50,
        totalTokens: 150,
        cacheHitTokens: 0,
        cacheMissTokens: 100,
        sessionCacheHitTokens: 0,
        sessionCacheMissTokens: 100,
        cost: 0.0042,
        currency: "CNY",
      },
    },
  });
  st = reducer(st, {
    type: "event",
    e: {
      kind: "usage",
      usage: {
        promptTokens: 200,
        completionTokens: 50,
        totalTokens: 250,
        cacheHitTokens: 0,
        cacheMissTokens: 200,
        sessionCacheHitTokens: 0,
        sessionCacheMissTokens: 300,
        cost: 0.015,
        currency: "USD",
      },
    },
  });
  ok(
    Math.abs((st.turnCostByCurrency.CNY ?? 0) - 0.0042) < 1e-12 &&
      Math.abs((st.turnCostByCurrency.USD ?? 0) - 0.015) < 1e-12,
    `S7 reducer separates mixed turn costs by currency (${JSON.stringify(st.turnCostByCurrency)})`,
  );

  const resetQuote: CostQuote = {
    original: { amount: "0", currency: "USD" },
    selected: { amount: "0", currency: "USD" },
    estimated: true,
    costComplete: true,
    displayComplete: true,
    complete: true,
    displayStatus: "matched",
    aggregateMode: "single_currency",
  };
  const afterReset = reducer(st, {
    type: "context",
    context: {
      used: 1200,
      window: 8000,
      sessionTokens: 1200,
      sessionCost: 0,
      sessionCurrency: "",
      sessionCostComplete: true,
      sessionCostQuote: resetQuote,
    },
  });
  ok(afterReset.sessionCost === 0, `S7 reducer overwrites stale sessionCost to 0 on authoritative reset zero (${afterReset.sessionCost})`);
  ok(afterReset.sessionCurrency === "USD", `S7 reducer adopts reset quote currency (${afterReset.sessionCurrency})`);
}

await act(async () => { stopPlanUsagePollingForTest(); });
dom.window.close();

const noise = unhandled.filter((reason) => !(reason instanceof Error && /ContextPanel|PlanUsage|OpenCodeGo|bridge/i.test(String((reason as Error).message))));
console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total${noise.length ? `, ${noise.length} unhandled` : ""}`);
if (failed > 0 || noise.length > 0) process.exit(1);

// Run: tsx src/__tests__/mcp-status-item.test.tsx
// Task 559 — MCP connection chip: aggregation rules, the diff-gated store
// publish, the item registry wiring, and the chip's render states.

import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { StatusBar } from "../components/StatusBar";
import { LocaleProvider } from "../lib/i18n";
import { sameMcpStatusSnapshot, summarizeMcpServers } from "../lib/mcpStatus";
import { STATUS_BAR_ITEM_IDS, normalizeStatusBarItems } from "../lib/statusBarItems";
import { useMcpStatusStore } from "../store/mcpStatus";
import type { ServerView } from "../lib/types";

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

function server(partial: Partial<ServerView>): ServerView {
  return {
    name: partial.name ?? "srv",
    transport: "stdio",
    status: "connected",
    autoStart: true,
    ...partial,
  } as ServerView;
}

console.log("\nmcp status chip: aggregation");

{
  ok(summarizeMcpServers([]).state === "hidden", "no servers hides the chip");
  ok(summarizeMcpServers([server({}), server({ name: "b" })]).state === "hidden", "all connected hides the chip");
  ok(summarizeMcpServers([server({}), server({ name: "deferred", status: "deferred" }), server({ name: "off", status: "disabled" })]).state === "hidden", "deferred and disabled servers stay out of scope");
  const connecting = summarizeMcpServers([server({}), server({ name: "b", status: "initializing" })]);
  ok(connecting.state === "connecting" && connecting.connecting === 1 && connecting.connected === 1 && connecting.total === 2, "initializing server yields connecting 1 of 2");
  const runtime = summarizeMcpServers([server({ name: "b", status: "unknown" as ServerView["status"], runtimeState: "connecting" })]);
  ok(runtime.state === "connecting" && runtime.connecting === 1 && runtime.total === 1, "runtimeState connecting counts without a settled status");
  const failed = summarizeMcpServers([server({ name: "a", status: "failed" }), server({ name: "b", status: "initializing" })]);
  ok(failed.state === "failed" && failed.failed === 1, "failed takes precedence over connecting");
}

console.log("\nmcp status chip: snapshot equality");

{
  // tl2360: the old joined signature only covered name/status/runtimeState/
  // availability; equality is field-by-field now and failure payloads compare.
  const base = [server({ name: "a" })];
  ok(sameMcpStatusSnapshot(base, [server({ name: "a" })]), "equal snapshots are the same snapshot");
  ok(!sameMcpStatusSnapshot(base, [server({ name: "a", status: "initializing" })]), "status change is a different snapshot");
  ok(!sameMcpStatusSnapshot(base, [server({ name: "a", status: "failed", error: "boom" })]), "a failed server with an error is never equal to its connected form");
  ok(
    sameMcpStatusSnapshot([server({ name: "a", status: "failed", error: "boom" })], [server({ name: "a", status: "failed", error: "boom" })]),
    "identical failure snapshots stay equal (dedupe keeps the chip flicker-free)",
  );
  ok(
    !sameMcpStatusSnapshot([server({ name: "a", status: "failed", error: "timeout" })], [server({ name: "a", status: "failed", error: "timeout " })]),
    "error text compares verbatim — trailing whitespace is a difference (no trim)",
  );
  ok(
    !sameMcpStatusSnapshot([server({ name: "a", status: "failed", error: "TIMEOUT" })], [server({ name: "a", status: "failed", error: "timeout" })]),
    "error text compares verbatim — case is a difference (no lowercasing)",
  );
  ok(
    !sameMcpStatusSnapshot([server({ name: "a", status: "failed", error: "x" })], [server({ name: "a", status: "failed", error: "x", authStatus: "required" })]),
    "authStatus change on a failed server is a difference",
  );
  ok(
    sameMcpStatusSnapshot([server({ name: "a", error: "carried" })], [server({ name: "a", error: "carried", tools: 99 })]),
    "irrelevant metadata on a non-failed server does not refresh",
  );
}

console.log("\nmcp status chip: store publish diff gate");

{
  const before = useMcpStatusStore.getState().servers;
  useMcpStatusStore.getState().publish([server({ name: "a" }), server({ name: "b", status: "failed" })]);
  const after = useMcpStatusStore.getState().servers;
  ok(after !== before && after.length === 2, "publish stores a changed snapshot");
  useMcpStatusStore.getState().publish([server({ name: "a" }), server({ name: "b", status: "failed" })]);
  ok(useMcpStatusStore.getState().servers === after, "publishing an unchanged snapshot keeps the state reference (no re-render, no flicker)");
}

console.log("\nmcp status chip: tl2360 — publish diff gate covers failure reason, authStatus and copy payload");

{
  // 初始清场允许 setState；随后只走 publish（部分旧用例 setState 绕过
  // publish，无法证明门本身——tl2360 的红证必须打在真实比较入口上）。
  await act(async () => { useMcpStatusStore.setState({ servers: [], failStreak: 0, paused: false }); });
  const first = [server({ name: "a", status: "failed", error: "launch failure: command not found" })];
  useMcpStatusStore.getState().publish(first);
  const afterFirst = useMcpStatusStore.getState().servers;
  ok(afterFirst === first, "tl2360 铺垫：首次失败快照入库（引用即传入对象）");

  // 场景 a：同名失败、仅 error 换原文。失败数仍 1，但用户必须立刻看到
  // 第二次的错误原文——门必须放行（旧签名 name:status:runtime:availability
  // 不含 error，签名不变 → 引用未换 → 弹窗与复制都是旧原文，tl2360 红证）。
  const second = [server({ name: "a", status: "failed", error: "dial tcp 127.0.0.1:8080: i/o timeout" })];
  useMcpStatusStore.getState().publish(second);
  const afterSecond = useMcpStatusStore.getState().servers;
  ok(afterSecond !== afterFirst, "tl2360 红证：同名失败仅换 error 原文必须替换 servers 引用");
  ok(afterSecond[0]?.error === "dial tcp 127.0.0.1:8080: i/o timeout", "tl2360 红证：入库快照携带第二次完整原文");
  ok(summarizeMcpServers(afterSecond).state === "failed" && (summarizeMcpServers(afterSecond) as { failed: number }).failed === 1, "tl2360：失败数仍为 1（同一服务）");

  // 对照：内容相同的新数组仍不刷新（tl559 去重保留）。
  useMcpStatusStore.getState().publish([server({ name: "a", status: "failed", error: "dial tcp 127.0.0.1:8080: i/o timeout" })]);
  ok(useMcpStatusStore.getState().servers === afterSecond, "tl2360 对照：相同内容新数组保持 servers 引用（去重保留）");

  // 场景 c：原文不变、单改 authStatus → 门也必须放行（auth 分类优先）。
  const withAuth = [server({ name: "a", status: "failed", error: "dial tcp 127.0.0.1:8080: i/o timeout", authStatus: "required" })];
  useMcpStatusStore.getState().publish(withAuth);
  const afterAuth = useMcpStatusStore.getState().servers;
  ok(afterAuth !== afterSecond, "tl2360 红证：同名失败原文不变仅 authStatus 变化必须替换 servers 引用");
  // 撤销授权要求：回到原建议。
  const authRevoked = [server({ name: "a", status: "failed", error: "dial tcp 127.0.0.1:8080: i/o timeout", authStatus: "none" })];
  useMcpStatusStore.getState().publish(authRevoked);
  ok(useMcpStatusStore.getState().servers !== afterAuth, "tl2360：authStatus 撤销同样替换引用（回到原建议）");

  // 对照：connected 仅无关字段变化保持引用（非失败项无关元数据不刷新）。
  useMcpStatusStore.getState().publish([server({ name: "a" })]);
  const afterConn = useMcpStatusStore.getState().servers;
  useMcpStatusStore.getState().publish([server({ name: "a", tools: 42, toolCount: 42 })]);
  ok(useMcpStatusStore.getState().servers === afterConn, "tl2360 对照：connected 仅无关字段变化保持 servers 引用");

  // 场景 e：重排、增删、failed → connected 改变渲染内容必须入库（状态库保留新顺序）。
  const reordered = [server({ name: "b", status: "failed", error: "boom" }), server({ name: "a" })];
  useMcpStatusStore.getState().publish(reordered);
  const afterReordered = useMcpStatusStore.getState().servers;
  ok(afterReordered === reordered, "tl2360：服务重排/增删内容已变必须入库");
  useMcpStatusStore.getState().publish([server({ name: "b" }), server({ name: "a" })]);
  ok(useMcpStatusStore.getState().servers !== afterReordered, "tl2360：最后一项 failed → connected 入库（失败归零收起弹窗）");

  // 暂停中的恢复读数即使内容相同也清 paused 与 failStreak（门描述查询健康，
  // 非载荷内容——tl1496b 语义保留）。
  useMcpStatusStore.setState({ failStreak: 3, paused: true });
  useMcpStatusStore.getState().publish([server({ name: "b" }), server({ name: "a" })]);
  const restored = useMcpStatusStore.getState();
  ok(restored.paused === false && restored.failStreak === 0, "tl2360：相同快照的恢复读数仍清 paused 与 failStreak");
}

console.log("\nmcp status chip: item registry");

{
  // tl2436: 默认组合精简后 mcp 不再默认可见——契约改为「仍在全集目录里可配置」
  // （芯片本身在舰队稳定时自隐藏，语义不变）。
  ok(STATUS_BAR_ITEM_IDS.includes("mcp"), "mcp stays configurable in the full item catalog");
  ok(normalizeStatusBarItems(["workspace", "mcp"]).join(",") === "workspace,mcp", "mcp survives normalization");
  ok(!normalizeStatusBarItems(["workspace", "cache"]).includes("mcp"), "a saved list without mcp keeps the user's explicit choice");
}

// Everything below renders the real component tree. jsdom + createRoot is
// required on purpose: renderToStaticMarkup would read zustand's server
// snapshot (the initial state) and never see the snapshots under test.
const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
Object.defineProperty(window, "matchMedia", {
  configurable: true,
  value: () => ({ matches: true, addEventListener() {}, removeEventListener() {} }),
});

// Stub the store's bridge read so the test snapshot is authoritative and no
// polling/refresh hits the mock bridge during assertions.
let refreshCalls = 0;
useMcpStatusStore.setState({
  refresh: () => {
    refreshCalls += 1;
    return Promise.resolve();
  },
});

let rootRef: Root | null = null;
async function renderChip(items: string[], onOpenMcp?: () => void): Promise<string> {
  if (!rootRef) {
    rootRef = createRoot(document.getElementById("root")!);
  }
  const root = rootRef;
  await act(async () => {
    root.render(
      <LocaleProvider>
        <StatusBar
          context={{ used: 0, window: 0, sessionTokens: 0 }}
          running={false}
          items={items}
          onOpenMcp={onOpenMcp}
        />
      </LocaleProvider>,
    );
  });
  return document.getElementById("root")!.innerHTML;
}

console.log("\nmcp status chip: render states");

{
  await act(async () => { useMcpStatusStore.setState({ servers: [server({ name: "a" }), server({ name: "b", status: "initializing" })] }); });
  const html = await renderChip(["workspace", "mcp"]);
  ok(html.includes("statusbar__mcp-spinner"), "connecting chip renders the spinner");
  ok(html.includes("connecting 1/2"), "connecting chip reads n/N in the default locale");
  ok(html.includes('data-statusbar-item="mcp"'), "connecting chip occupies its configured slot");
  ok(!html.includes("statusbar__mcp--failed"), "connecting chip does not render the failed treatment");

  await act(async () => { useMcpStatusStore.setState({ servers: [server({ name: "a" }), server({ name: "b", status: "initializing" })] }); });
  const stable = await renderChip(["workspace", "mcp"]);
  ok(stable.includes("connecting 1/2"), "chip state is stable across renders within one refresh cycle");

  await act(async () => { useMcpStatusStore.setState({ servers: [server({ name: "a" }), server({ name: "b" })] }); });
  const allConnected = await renderChip(["workspace", "mcp"]);
  ok(!allConnected.includes('data-statusbar-item="mcp"'), "fully connected fleet leaves the status bar untouched");

  await act(async () => { useMcpStatusStore.setState({ servers: [server({ name: "a" }), server({ name: "b", status: "failed" })] }); });
  const failedHtml = await renderChip(["workspace", "mcp"]);
  ok(failedHtml.includes("statusbar__mcp--failed"), "failed chip uses the warning treatment");
  ok(failedHtml.includes("MCP failed 1"), "failed chip counts failed servers");
  ok(failedHtml.includes("<button"), "failed chip is clickable");

  await act(async () => { useMcpStatusStore.setState({ servers: [server({ name: "a", status: "failed" })] }); });
  const offHtml = await renderChip(["workspace"]);
  ok(!offHtml.includes('data-statusbar-item="mcp"'), "turning the item off in settings removes the chip");
}

console.log("\nmcp status chip: interactive click-through");

{
  let opened = false;
  await act(async () => { useMcpStatusStore.setState({ servers: [server({ name: "a", status: "failed" })] }); });
  const html = await renderChip(["mcp"], () => { opened = true; });
  ok(refreshCalls >= 1, "chip refreshes the snapshot when it becomes visible");
  const failedButton = document.querySelector<HTMLButtonElement>("button.statusbar__mcp--failed");
  ok(failedButton != null && html.includes("<button"), "failed chip renders as a button");
  // tl1481: the click now drills into the failure-advice popover first; the
  // management page moved one hop down into the popover footer.
  // tl2115 把 advice popover 转 React.lazy——chunk 解析与 act 重入竞争在 jsdom
  // 内偶不落定（Suspense 恒 fallback）：预触发动态 import 落模块缓存 + 有界
  // 等待（rot154 批3；emoji-picker/ImageViewer 同款对冲；断言语义不变）。
  await import("../components/McpFailureAdvicePopover");
  await act(async () => { failedButton?.click(); });
  for (let i = 0; i < 20 && document.querySelector(".mcp-advice-popover") === null; i++) {
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
  }
  ok(document.querySelector(".mcp-advice-popover") != null, "clicking the failed chip opens the failure-advice popover");
  ok(!opened, "clicking the failed chip no longer opens the management page directly");
  const managerButton = document.querySelector<HTMLButtonElement>(".mcp-advice-popover__footer button");
  ok(managerButton != null, "the advice popover keeps the management page reachable");
  await act(async () => { managerButton?.click(); });
  ok(opened, "the popover footer opens the MCP management page");

  await act(async () => { useMcpStatusStore.setState({ servers: [server({ name: "a" })] }); });
  const settled = await renderChip(["mcp"], () => { opened = true; });
  ok(!settled.includes("statusbar__mcp--failed"), "chip disappears once the fleet settles, without a settings change");
  ok(!settled.includes('data-statusbar-item="mcp"'), "settled chip frees its slot entirely");
}

if (rootRef) {
  await act(async () => { rootRef!.unmount(); });
}
useMcpStatusStore.setState({ servers: [] });
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);

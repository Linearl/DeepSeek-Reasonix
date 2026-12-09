// Run: tsx src/__tests__/tl2150-a11y-roles.test.tsx
// tl2150 #10（tl2129 盘点 D10 缺口）：无障碍 role 零散补齐的断言面。
//   ① NoticeCard 统一 role=status——原仅 incomplete_read 挂载（读屏听不出
//     「这是条状态条目」），现在所有 notice 面（含 T8 unapplied_steer）恒挂；
//   ② PhaseCard role=status——过程状态行可辨、新阶段 polite 播报；
//   ③ steer 非占位气泡 role=status——723 deferred 占位是 button 本就可辨，
//     非占位气泡此前只有 title；
//   ④ 群聊消息行 role=listitem（宿主流容器 role=list 见 ChannelChatPanel/
//     ChannelWorkspacePanel）；撤回墓碑不入列表（非消息条目）。
//
// 读屏语义说明（验收③）：status = polite live region（初始渲染不播报，运行
// 中新到的条目播报「状态」）；list/listitem = 消息流以列表语义导航（「列表，
// N 项」+逐条定位），与 SettingsPanel 模型列表同款惯例。
//
// harness：先 installDom() 再动态 import react-dom（textarea/input 事件系列
// 无关本件，但 act/render 依赖 window 存在后的同一份 react 实例——见
// tl2150-imsource-edit-pencil 文件头注记）。

import { JSDOM } from "jsdom";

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

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

function installDom() {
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
  globalThis.Event = dom.window.Event;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.MutationObserver = dom.window.MutationObserver;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: true,
      media: "(prefers-reduced-motion: reduce)",
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

installDom();
// jsx=react-jsx（自动 runtime，tsconfig.json）——无需绑定 React 命名空间。
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { NoticeCard, PhaseCard, SteerCard } = await import("../components/TranscriptCards");
const { ChannelMessageStream, } = await import("../components/ChannelMessageStream");
const { HUMAN_LOCAL } = await import("../components/ChannelChatPanel");

type NoticeItemLite = Parameters<typeof NoticeCard>[0]["item"];

function flushTimers(ms = 0): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function main() {
  const dom = (globalThis.window as unknown as JSDOM["window"] & { close(): void });

  /** 每案独立容器+root（React 19 unmount 后容器不可复用；新容器免复用告警）。 */
  const mounted: Array<ReturnType<typeof createRoot>> = [];
  function withRoot(render: (root: ReturnType<typeof createRoot>) => void): void {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    mounted.push(root);
    act(render.bind(null, root));
  }

  const noticeItem = (over: Partial<NoticeItemLite>): NoticeItemLite => ({
    kind: "notice",
    id: "n1",
    level: "info",
    text: "这是一条 notice 正文",
    ...over,
  });
  const renderNotice = (item: NoticeItemLite): string => {
    let cls = "";
    withRoot((root) => {
      root.render(<LocaleProvider><NoticeCard item={item} /></LocaleProvider>);
    });
    const node = document.querySelector(".notice-line");
    cls = node?.getAttribute("role") ?? "";
    return cls;
  };

  // ① NoticeCard 全 notice 面恒挂 role=status（原缺口=仅 incomplete_read）。
  eq(renderNotice(noticeItem({ code: "unapplied_steer", text: "↪ 这条引导未被应用，正文随意长一点也无所谓" })), "status", "① T8 unapplied_steer notice carries role=status (was: no role at all)");
  eq(renderNotice(noticeItem({ code: "session_recovery_forked" })), "status", "① generic info notice carries role=status");
  eq(renderNotice(noticeItem({ code: "incomplete_read", level: "warn" })), "status", "① incomplete_read keeps role=status (no regression)");

  // ② PhaseCard：过程状态行 role=status。
  {
    let role = "";
    withRoot((root) => {
      root.render(<LocaleProvider><PhaseCard id="p1" text="正在读取文件" /></LocaleProvider>);
    });
    role = document.querySelector(".phase")?.getAttribute("role") ?? "";
    eq(role, "status", "② PhaseCard carries role=status");
  }

  // ③ steer 非占位气泡 role=status；deferred 占位保持 button 语义不变。
  {
    withRoot((root) => {
      root.render(<LocaleProvider><SteerCard id="s1" text="这是一条普通引导正文" /></LocaleProvider>);
    });
    const bubble = document.querySelector(".steer-line__bubble");
    eq(bubble?.getAttribute("role"), "status", "③ non-deferred steer bubble carries role=status");
    ok(bubble?.getAttribute("aria-expanded") == null, "③ non-deferred bubble is not a toggle (stays a status region)");
  }
  {
    withRoot((root) => {
      root.render(<LocaleProvider><SteerCard id="s2" text="deferred 占位正文" deferred /></LocaleProvider>);
    });
    const placeholder = document.querySelector(".steer-line__bubble--deferred");
    ok(Boolean(placeholder), "③ deferred placeholder still renders");
    eq(placeholder?.tagName, "BUTTON", "③ deferred placeholder stays a button (723 语义不动)");
    eq(placeholder?.getAttribute("role"), null, "③ deferred placeholder keeps no status role (interactive element)");
  }

  // ④ 群聊消息行 role=listitem；撤回墓碑不入列表。
  {
    type Msg = Parameters<typeof ChannelMessageStream>[0]["messages"][number];
    const memberDetails = [
      { contact: HUMAN_LOCAL, type: "human" as const, joinedAt: 1 },
      { contact: "sc_dev", type: "session" as const, joinedAt: 2 },
    ];
    const messages: Msg[] = [
      { id: "m1", sender: HUMAN_LOCAL, body: "第一条", at: 1, fanout: [] },
      { id: "m2", sender: "sc_dev", body: "第二条", at: 2, fanout: [] },
      { id: "m3", sender: "sc_dev", body: "已撤回", at: 3, fanout: [], cancelledAt: 4 },
    ];
    withRoot((root) => {
      root.render(
        <LocaleProvider>
          {/* 宿主流容器在 ChannelChatPanel/ChannelWorkspacePanel 挂 role=list；
              本处给出等价容器以断言行级 listitem 语义。 */}
          <div role="list" aria-label="群聊消息列表">
            <ChannelMessageStream messages={messages} memberDetails={memberDetails} directoryTitle={(id) => (id === HUMAN_LOCAL ? "You" : id)} />
          </div>
        </LocaleProvider>,
      );
    });
    const rows = Array.from(document.querySelectorAll(".channel-chat__row"));
    eq(rows.length, 2, "④ two message rows render (recalled collapses to a tombstone row, no listitem)");
    eq(rows.every((row) => row.getAttribute("role") === "listitem"), true, "④ every message row carries role=listitem");
    const tombstone = document.querySelector(".channel-chat__tombstone");
    ok(Boolean(tombstone), "④ recalled tombstone renders");
    eq(tombstone?.getAttribute("role"), null, "④ tombstone stays out of the list semantics (not a message)");
  }

  for (const root of mounted) {
    await act(async () => { root.unmount(); await flushTimers(); });
  }
  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
  dom.close();
}

void main();

// Run: node scripts/tsx-test.mjs src/__tests__/tl2525-inbox-preview-ellipsis.test.tsx
//
// tl2525 验收——信箱面板消息行文字漏字截断（缺确定性截断策略）。
//
// 修法：预览行截断策略显式化——单行 ellipsis（text-overflow: ellipsis +
// white-space: nowrap + overflow: hidden + min-width: 0），任何容器宽度/
// 主题环境下截断必有「…」提示，杜绝无提示的中间漏字；列表行与对话链条目
// 两处预览的 title 均载预览全文（hover 可读被截断部分）；全文仍走详情弹窗。
//
//   A 破坏即红（任务书验收4）：.collab-inbox-panel__preview 必须带显式
//     text-overflow: ellipsis / white-space: nowrap / overflow: hidden /
//     min-width: 0——截断策略从浏览器默认（隐式）升为显式契约。
//   B DOM 面（jsdom + 假绑定，tl2495 块 C 同款 harness）：
//     B1 五个筛选桶（全部/审批/提及/自动化/系统）的行预览同走一个类面
//        （任务书验收3：各筛选 tab 同样式回归）；
//     B2 长文本行 title 载全文、textContent 不被前端截短（任务书验收2）；
//     B3 短文本行原样展示（截断面不误伤短行）；
//     B4 对话链条目预览 title 同载全文（共享类面第二消费方）；
//     B5 详情弹窗全文正文不受预览截断影响（non-goal 面：读全文入口在）。
//
// jsdom 不解析 CSS——截断契约钉样式源文本（tl2494/tl2495 同款口径）；
// 真浏览器 ellipsis 读数另由 vite dev 探针核对（交付回执随附）。

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const same = actual === expected;
  if (same) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}
const wait = (ms = 0) => new Promise((r) => setTimeout(r, ms));

// ══════════════════ A. 破坏即红：截断策略显式契约 ══════════════════
{
  const { readFileSync } = await import("node:fs");
  const { join, dirname } = await import("node:path");
  const { fileURLToPath } = await import("node:url");
  const here = dirname(fileURLToPath(import.meta.url));
  const cssText = readFileSync(join(here, "..", "styles.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const cssRule = (selector: string): string => {
    const start = cssText.indexOf(selector);
    if (start < 0) return "";
    const end = cssText.indexOf("}", start);
    return cssText.slice(start, end < 0 ? cssText.length : end);
  };

  const previewRule = cssRule(".collab-inbox-panel__preview {");
  ok(previewRule.length > 0, "A .collab-inbox-panel__preview 规则在位");
  ok(previewRule.includes("text-overflow: ellipsis"), "A 截断策略显式：text-overflow: ellipsis（任务书验收4 破坏即红）");
  ok(previewRule.includes("white-space: nowrap"), "A 截断策略显式：white-space: nowrap（单行确定性）");
  ok(previewRule.includes("overflow: hidden"), "A 截断策略显式：overflow: hidden（ellipsis 生效前置）");
  ok(previewRule.includes("min-width: 0"), "A 截断策略显式：min-width: 0（对话链等其它 flex 父级可收缩）");
  // 行内 flex 收缩约束保留（tl2084 C 锚：正文 basis 100% 独占整行 + 可收缩）。
  const rowPreview = cssText.indexOf(".collab-inbox-panel__row > .collab-inbox-panel__preview {");
  const rowPreviewRule = rowPreview >= 0 ? cssText.slice(rowPreview, cssText.indexOf("}", rowPreview)) : "";
  ok(rowPreviewRule.includes("flex: 1 1 100%") && rowPreviewRule.includes("min-width: 0"),
    "A 列表行预览 flex:1 1 100% + min-width:0 保留（tl2084 C 锚不动）");
}

// ══════════════════ B. DOM 面：五桶同面 + title 全文 ══════════════════
{
  const { JSDOM } = await import("jsdom");
  class TestResizeObserver { observe() {} unobserve() {} disconnect() {} }
  const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  (globalThis as unknown as { window: unknown }).window = dom.window;
  globalThis.document = dom.window.document;
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Element = dom.window.Element;
  globalThis.Event = dom.window.Event;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  globalThis.ResizeObserver = TestResizeObserver;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: false, media: "", onchange: null,
      addEventListener() {}, removeEventListener() {}, addListener() {}, dispatchEvent: () => false,
    }),
  });

  type Entry = {
    id: string; from: string; to: string; at: number; threadId: string; bucket: string;
    channel?: string; preview: string; body?: string; delivered: boolean; read: boolean; dismissed?: boolean;
  };
  // 长系统提示类文本（比后端 160 rune 截断更长——断言前端不再二次裁短）。
  const longPreview = "系统提示：这是一条非常长的系统提示类文本，用于验证信箱消息行在单行省略号截断策略下 hover 可读全文、详情弹窗可读全文，绝无无提示的中间漏字。".repeat(3);
  const entries: Entry[] = [
    { id: "s1", from: "sc_sys", to: "sc_main", at: 1_700_000_000_000, threadId: "s1", bucket: "system", preview: longPreview, body: longPreview + "\n第二行全文", delivered: true, read: false },
    { id: "ap1", from: "sc_a", to: "sc_main", at: 1_700_000_001_000, threadId: "ap1", bucket: "approval", preview: "短文本预览", delivered: true, read: false },
    { id: "m1", from: "sc_b", to: "sc_main", at: 1_700_000_002_000, threadId: "m1", bucket: "mention", preview: "提及预览文本", delivered: true, read: true },
    { id: "au1", from: "sc_c", to: "sc_main", at: 1_700_000_003_000, threadId: "au1", bucket: "automation", preview: "自动化预览文本", delivered: true, read: true },
    { id: "all1", from: "sc_d", to: "sc_main", at: 1_700_000_004_000, threadId: "all1", bucket: "mention", preview: "全部桶内普通预览", delivered: true, read: true },
  ];
  const snapshotNow = (rows: Entry[]) => ({
    revision: `${rows.length}.0.0`,
    settings: { retention: "7d" },
    total: rows.length, returned: rows.length, truncated: false,
    entries: rows,
    allTotal: rows.length,
  });
  let baseEntries: Entry[] = entries;
  const chains: {
    revision: string; settings: { retention: string }; total: number;
    chains: Array<{ threadId: string; participants: string[]; count: number; firstAt: number; lastAt: number; preview: string; entries: Entry[] }>;
  } = {
    revision: "1.0.0", settings: { retention: "7d" }, total: 1,
    chains: [{
      threadId: "s1", participants: ["sc_sys", "sc_main"], count: 1,
      firstAt: entries[0].at, lastAt: entries[0].at, preview: longPreview,
      entries: [entries[0]],
    }],
  };
  const bindings = {
    async ListCollabMail(...args: unknown[]) {
      void args;
      return snapshotNow(baseEntries);
    },
    async ListCollabMailChains() {
      return chains;
    },
    async CountUnreadCollabMail() { return baseEntries.filter((e) => !e.read).length; },
    async ReadCollabMail(id: string) {
      const hit = baseEntries.find((e) => e.id === id);
      return hit ? { entry: hit, body: hit.body ?? hit.preview } : null;
    },
    async DismissCollabMail() { return snapshotNow(baseEntries); },
    async MarkCollabMailRead() { return snapshotNow(baseEntries); },
    async UndismissCollabMail() { return snapshotNow(baseEntries); },
    async MarkCollabMailDecided() { return snapshotNow(baseEntries); },
    async SetCollabMailRetention() { return snapshotNow(baseEntries); },
    async SetCollabMailCleanupRule() { return snapshotNow(baseEntries); },
    async CleanCollabMailNow() { return { removed: 0, snapshot: snapshotNow(baseEntries) }; },
    async DeleteCollabMail() { return snapshotNow(baseEntries); },
    async ClearAllCollabMail() { return { removed: 0, snapshot: snapshotNow(baseEntries) }; },
  };

  const { act } = await import("react");
  const { createRoot } = await import("react-dom/client");
  const { LocaleProvider } = await import("../lib/i18n");
  const { CollabInboxPanel, setCollabInboxOpen } = await import("../components/CollabInboxPanel");
  type Bindings = import("../components/CollabInboxPanel").CollabInboxBindings;

  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <CollabInboxPanel bindings={bindings as unknown as Bindings} cleanAckTimeoutMs={80} cleanNoteTtlMs={120} />
      </LocaleProvider>,
    );
  });
  setCollabInboxOpen(true);
  const settle = async (rounds = 6) => {
    for (let i = 0; i < rounds; i += 1) await act(async () => { await wait(); });
  };
  await settle();
  const panel = () => document.querySelector(".collab-inbox-panel")!;
  ok(panel() != null, "B 信箱面板渲染");
  await settle(10);

  // B1 五桶行同走一个预览类面（列表视图一次拉全桶，行上桶徽各异、类面同一）。
  const previewButtons = Array.from(panel().querySelectorAll<HTMLElement>(".collab-inbox-panel__preview--btn"));
  ok(previewButtons.length >= 5, `B1 列表行预览按钮全部渲染（拿到 ${previewButtons.length} 行，覆盖全部/审批/提及/自动化/系统五桶）`);
  const bucketBadges = Array.from(panel().querySelectorAll<HTMLElement>("[class*='collab-inbox-panel__bucketbadge']"))
    .map((el) => /collab-inbox-panel__bucketbadge--(\w+)/.exec(el.className)?.[1] ?? "");
  const distinctBuckets = new Set(bucketBadges.filter((b) => b !== ""));
  ok(
    ["approval", "mention", "automation", "system"].every((b) => distinctBuckets.has(b)),
    `B1 五桶徽标在场（${Array.from(distinctBuckets).join("/")}）——同一样式面覆盖各筛选 tab`,
  );
  ok(
    previewButtons.every((btn) => btn.className.includes("collab-inbox-panel__preview ")),
    "B1 各桶行预览同走 .collab-inbox-panel__preview 类面（CSS 截断契约按类全局生效）",
  );

  // B2 长文本行：title 载全文（hover 可读被截断部分，任务书验收2）；
  // textContent 全文在前端不被二次裁短（截断只由 CSS ellipsis 呈现）。
  const longBtn = previewButtons.find((btn) => btn.textContent === longPreview);
  ok(longBtn != null, "B2 长系统提示行在列表中");
  eq(longBtn!.getAttribute("title"), longPreview, "B2 长文本行 title 载预览全文（hover 可读）");
  eq(longBtn!.textContent, longPreview, "B2 长文本行 textContent 不被前端截短（截断只交给 CSS ellipsis）");

  // B3 短文本行原样（截断面不误伤短行）。
  const shortBtn = previewButtons.find((btn) => btn.textContent === "短文本预览");
  ok(shortBtn != null, "B3 短文本行在列表中");
  eq(shortBtn!.getAttribute("title"), "短文本预览", "B3 短文本行 title 同步全文（契约一致）");
  eq(shortBtn!.textContent, "短文本预览", "B3 短文本行内容原样");

  // B4 对话链条目预览（共享类面第二消费方）：title 载全文。
  const viewButtons = () => Array.from(panel().querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__viewtoggle button"));
  await act(async () => { viewButtons().find((b) => b.textContent === "Chains")!.click(); });
  await settle(6);
  const chainToggle = () => Array.from(panel().querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__chainhead"))[0];
  ok(chainToggle() != null, "B4 对话链头渲染");
  await act(async () => { chainToggle()!.click(); });
  await settle(6);
  const chainPreview = panel().querySelector<HTMLElement>(".collab-inbox-panel__chainentry .collab-inbox-panel__preview");
  ok(chainPreview != null, "B4 链内条目预览渲染（共享类面）");
  eq(chainPreview!.getAttribute("title"), longPreview, "B4 链内条目 title 载全文（第二消费方同契约）");

  // B5 详情弹窗全文不受预览截断影响（读全文入口在；non-goal 面：数据零改动）。
  await act(async () => { viewButtons().find((b) => b.textContent === "List")!.click(); });
  await settle(6);
  const longRowButton = Array.from(panel().querySelectorAll<HTMLElement>(".collab-inbox-panel__preview--btn"))
    .find((btn) => btn.textContent === longPreview)!;
  await act(async () => { longRowButton.click(); });
  await settle(8);
  const detailBody = document.querySelector<HTMLElement>(".collab-inbox-detail__body");
  ok(detailBody != null, "B5 详情弹窗打开");
  ok((detailBody!.textContent ?? "").includes("第二行全文"), "B5 详情弹窗载完整正文（预览截断面不牵连读全文入口）");
  ok(!(detailBody!.className.includes("collab-inbox-panel__preview")), "B5 详情正文不经预览类面（截断策略不外溢到全文视图）");

  await act(async () => { root.unmount(); });
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
console.log("PASS tl2525: inbox preview rows carry an explicit single-line ellipsis contract with full-text title");

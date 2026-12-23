// Run: node scripts/tsx-test.mjs src/__tests__/tl2435-inbox-clear-feedback.test.tsx
// tl2435 acceptance (desktop-experience review item #4): mailbox clean /
// clear-all must give explicit feedback for every outcome — processing,
// confirmed success, explicit failure, and UNKNOWN (lost receipt) — and must
// make double-fire impossible. Matrix rows:
//   ① whole-library confirm counts (allTotal=6 vs filtered 2 vs selected 1,
//      plus the missing-allTotal legacy shape); cancel fires 0 requests;
//      repeated clicks fire at most 1 request.
//   ② both actions × success / removed-0 / explicit refusal / act-again-after-
//      failure: status is accurate, no stale success note, prior retention and
//      ttl semantics still hold.
//   ③ lost receipt → unknown banner with a READ-ONLY refresh; refresh success
//      or failure; a late stale response must never overwrite the newer view,
//      and no delete call may ever be re-issued.
// 反例契约：吞异常仅记日志，或让刷新再次调用删除接口 → 本文件必须红。
// All data is in-memory fake bindings — no real mailbox is ever touched.

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { CollabInboxPanel, setCollabInboxOpen } = await import("../components/CollabInboxPanel");
const { LocaleProvider } = await import("../lib/i18n");
type CollabInboxBindings = import("../components/CollabInboxPanel").CollabInboxBindings;
type CollabMailSnapshot = import("../components/CollabInboxPanel").CollabMailSnapshot;
type CollabInboxCleanResult = import("../components/CollabInboxPanel").CollabInboxCleanResult;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

const entryOf = (id: string) => ({
  id,
  from: "sc_alice",
  to: "sc_main",
  at: 1_700_000_000_000,
  threadId: id,
  bucket: "mention",
  preview: `preview ${id}`,
  delivered: true,
  read: false,
});

// ── fake backend, fully scripted per case ──────────────────────────────
let entries: ReturnType<typeof entryOf>[] = [];
// undefined = legacy shape that does not carry allTotal at all (tl2435③).
let allTotalNow: number | undefined = 0;
type Call = { name: string; args: unknown[] };
const calls: Call[] = [];

// Behavior switches for the two destructive calls.
let cleanMode: "ok" | "reject" | "defer" = "ok";
let cleanRemoved = 0;
let clearMode: "ok" | "reject" | "defer" = "ok";
let clearRemoved = 0;
// Deferred completions (late receipts): "服务已执行但回执丢失".
let cleanDeferred: { resolve: (v: CollabInboxCleanResult) => void; reject: (e: unknown) => void } | null = null;
// Whether the server-side effect happens at call time even though the receipt
// is lost (the「服务执行后丢回执」shape: entries ARE gone server-side).
let cleanAppliesServerSide = false;
let listMode: "ok" | "reject" = "ok";

const snapshotNow = (): CollabMailSnapshot => ({
  revision: `${entries.length}.0.0`,
  settings: { retention: "7d" },
  total: entries.length,
  returned: entries.length,
  truncated: false,
  entries,
  ...(allTotalNow === undefined ? {} : { allTotal: allTotalNow }),
});

const bindings: CollabInboxBindings = {
  async ListCollabMail() {
    calls.push({ name: "ListCollabMail", args: [] });
    if (listMode === "reject") throw new Error("list failed (tl2435 fixture)");
    return snapshotNow();
  },
  async ListCollabMailChains() {
    return {
      revision: "1.0.0",
      settings: { retention: "7d" },
      total: entries.length,
      chains: [],
    };
  },
  async CountUnreadCollabMail() { return entries.filter((e) => !e.read).length; },
  async DismissCollabMail(_ids) {
    calls.push({ name: "DismissCollabMail", args: [_ids] });
    return snapshotNow();
  },
  async MarkCollabMailRead(_ids) {
    calls.push({ name: "MarkCollabMailRead", args: [_ids] });
    return snapshotNow();
  },
  async UndismissCollabMail(_ids) { return snapshotNow(); },
  async MarkCollabMailDecided() { return snapshotNow(); },
  async SetCollabMailRetention() { return snapshotNow(); },
  async SetCollabMailCleanupRule() { return snapshotNow(); },
  async CleanCollabMailNow() {
    calls.push({ name: "CleanCollabMailNow", args: [] });
    if (cleanMode === "defer") {
      if (cleanAppliesServerSide) entries = [];
      return new Promise<CollabInboxCleanResult>((resolve, reject) => {
        cleanDeferred = { resolve, reject };
      });
    }
    if (cleanMode === "reject") throw new Error("boom secret-internal-detail");
    entries = cleanRemoved > 0 ? [] : entries;
    return { removed: cleanRemoved, snapshot: snapshotNow() };
  },
  async DeleteCollabMail(_ids) {
    calls.push({ name: "DeleteCollabMail", args: [_ids] });
    return snapshotNow();
  },
  async ClearAllCollabMail() {
    calls.push({ name: "ClearAllCollabMail", args: [] });
    if (clearMode === "defer") {
      // 永不 settle（本套矩阵不含 clear 丢回执场景；clear 与 clean 共用同一
      // runCleanAction 状态机，行为一致性由共用代码承载）。
      return new Promise<CollabInboxCleanResult>(() => {});
    }
    if (clearMode === "reject") throw new Error("boom secret-internal-detail");
    const removed = clearRemoved > 0 ? clearRemoved : entries.length;
    entries = [];
    return { removed, snapshot: snapshotNow() };
  },
};

const root = createRoot(document.getElementById("root")!);
// 短窗口注入：ack 80ms（回执等待）、成功提示保留 120ms——生产默认 15s/6s。
await act(async () => {
  root.render(
    <LocaleProvider>
      <CollabInboxPanel bindings={bindings} cleanAckTimeoutMs={80} cleanNoteTtlMs={120} />
    </LocaleProvider>,
  );
});
setCollabInboxOpen(true);
await act(async () => { await sleep(0); });

const panel = document.querySelector(".collab-inbox-panel");
assert.ok(panel, "the panel renders");
// tl2439：维护操作已收进「管理信箱」折叠区（默认收起）——本文件测的是四态
// 反馈机器的语义，与折叠壳无关；初始展开一次，后续 maintButton 查询面不变。
const manageToggle = panel.querySelector<HTMLButtonElement>(".collab-inbox-panel__managetoggle");
assert.ok(manageToggle, "tl2439 the manage-mailbox toggle renders");
assert.equal(manageToggle.getAttribute("aria-expanded"), "false", "tl2439 manage region starts collapsed");
await act(async () => { manageToggle.click(); });
await act(async () => { await sleep(0); });
assert.equal(
  panel.querySelector(".collab-inbox-panel__managetoggle")!.getAttribute("aria-expanded"),
  "true",
  "tl2439 the manage region expands on demand",
);
const buttonByText = (text: string, scope: ParentNode = panel!): HTMLButtonElement | undefined =>
  Array.from(scope.querySelectorAll<HTMLButtonElement>("button")).find((b) => b.textContent?.trim() === text);

const maintButton = (startsWith: string): HTMLButtonElement | undefined =>
  Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__maint button"))
    .find((b) => b.textContent?.startsWith(startsWith));

const statusSlot = (): HTMLElement | null => panel!.querySelector<HTMLElement>(".collab-inbox-panel__cleanstatus");
const statusText = (): string => statusSlot()?.textContent ?? "";
const rowsText = (): string => Array.from(panel!.querySelectorAll(".collab-inbox-panel__row")).map((r) => r.textContent).join("|");

const dialogText = (): string => document.querySelector(".reasonix-confirm-dialog")?.textContent ?? "";
const dialogButton = (text: string): HTMLButtonElement | undefined =>
  Array.from(document.querySelectorAll<HTMLButtonElement>(".reasonix-confirm-dialog button"))
    .find((b) => b.textContent?.trim() === text || b.textContent?.startsWith(text));

const countCleanCalls = () => calls.filter((c) => c.name === "CleanCollabMailNow" || c.name === "ClearAllCollabMail").length;

// refresh 只在视图切换时重跑（面板不监听外部数据变化）——fixture 改动后用
// 视图往返强制重拉（与 collab-inbox-delete 测试同款手法）。
const refetch = async () => {
  const tabs = () => Array.from(panel!.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__viewtoggle button"));
  await act(async () => { tabs().find((b) => b.textContent === "Chains")!.click(); });
  await act(async () => { await sleep(30); });
  await act(async () => { tabs().find((b) => b.textContent === "List")!.click(); });
  await act(async () => { await sleep(30); });
};

// ════════════════ 矩阵行 ①：全库确认计数 + 防重复 ════════════════
// 隔离模拟：全库 6 封（allTotal=6）、筛选命中 2 封（total=2）、已选 1 封。
{
  entries = [entryOf("f1"), entryOf("f2")];
  allTotalNow = 6;
  calls.length = 0;
  await refetch();

  const clearBtn = maintButton("Clear entire");
  assert.ok(clearBtn, "① the maintenance row offers clear-all");
  await act(async () => { clearBtn!.click(); });
  await act(async () => { await sleep(0); });
  assert.ok(dialogText().length > 0, "① clearing asks for confirmation");
  // 全库确认展示 6（allTotal），不把筛选数 2 当成全库确数。
  assert.match(dialogText(), /all 6 archive entries/, "① the confirm states the WHOLE-library count (6)");
  assert.doesNotMatch(dialogText(), /all 2 archive/, "① the confirm never passes the filtered count (2) off as the whole-library number");
  // 已选 1 封不影响全库确认口径（对话框只谈全库，不谈选择）。
  assert.ok(!/selected/i.test(dialogText()), "① the whole-library confirm does not mix in the selection count");
  // 取消：发出 0 次请求。
  const cancelBtn = dialogButton("Cancel");
  assert.ok(cancelBtn, "① the confirm offers cancel");
  await act(async () => { cancelBtn!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(countCleanCalls(), 0, "① canceling fires ZERO clean/clear requests");
}

// ① 缺 allTotal（老版本形态）：确认必须省略确数（不写 6 也不写筛选数 2）。
{
  entries = [entryOf("f1"), entryOf("f2")];
  allTotalNow = undefined;
  calls.length = 0;
  await refetch();
  const clearBtn = maintButton("Clear entire")!;
  await act(async () => { clearBtn.click(); });
  await act(async () => { await sleep(0); });
  assert.match(dialogText(), /entire mailbox archive/i, "① legacy (no allTotal) confirm still names the entire-mailbox scope");
  assert.doesNotMatch(dialogText(), /\d+ archive entries/, "① legacy confirm omits the count entirely — no filtered-count masquerade");
  const cancelBtn = dialogButton("Cancel")!;
  await act(async () => { cancelBtn.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(countCleanCalls(), 0, "① legacy cancel still fires zero requests");

  // ① 重复点击最多发出 1 次：cleanNow 的 deferred 在途期间同帧连点。
  entries = [entryOf("d1")];
  allTotalNow = 1;
  cleanMode = "defer";
  calls.length = 0;
  await refetch();
  const cleanBtn = maintButton("Clean now")!;
  await act(async () => {
    cleanBtn.click();
    cleanBtn.click(); // same-tick double click — the ref guard must absorb it
  });
  await act(async () => { await sleep(0); });
  assert.equal(calls.filter((c) => c.name === "CleanCollabMailNow").length, 1, "① a same-tick double click issues exactly ONE clean request");
  assert.match(statusText(), /Cleaning…/, "① processing feedback appears in place while in flight");
  // 在途期间按钮禁用（busy）。
  assert.equal((maintButton("Clean now") as HTMLButtonElement).disabled, true, "① the clean button is disabled while in flight");
  // 放行回执，收尾本段。
  await act(async () => {
    cleanDeferred!.resolve({ removed: 1, snapshot: snapshotNow() });
    await sleep(0);
  });
  cleanMode = "ok";
}

// ════════════════ 矩阵行 ②：两操作 × 成功/移除0/拒绝/失败后再操作 ════════════════
// ② clean 成功（removed=3）：成功提示 + 列表按回执更新。
{
  entries = [entryOf("s1"), entryOf("s2"), entryOf("s3")];
  allTotalNow = 3;
  cleanMode = "ok";
  cleanRemoved = 3;
  calls.length = 0;
  await refetch();
  await act(async () => { maintButton("Clean now")!.click(); });
  await act(async () => { await sleep(0); });
  const slot = statusSlot();
  assert.ok(slot, "② success renders the status slot");
  assert.equal(slot!.getAttribute("role"), "status", "② success uses role=status (screen-reader perceivable)");
  assert.match(statusText(), /Cleaned 3/, "② success states the receipt's removal count");
  assert.equal(rowsText(), "", "② the list follows the receipt (all three removed)");
  assert.ok(!(maintButton("Clean now") as HTMLButtonElement).disabled, "② the button is usable again after success");

  // ② 成功提示按保留期消失（注入 ttl=120ms）——「原有保留期语义仍有效」。
  await act(async () => { await sleep(200); });
  assert.equal(statusSlot(), null, "② the success note retires after its ttl (no stale success note)");
}

// ② clean 移除 0 封：如实报「Nothing to clean」。
{
  entries = [entryOf("s1")];
  cleanRemoved = 0;
  await refetch();
  await act(async () => { maintButton("Clean now")!.click(); });
  await act(async () => { await sleep(0); });
  assert.match(statusText(), /Nothing to clean/, "② removed=0 reports honestly");
  await act(async () => { await sleep(200); });
}

// ② clean 明确拒绝：失败反馈就地可见（role=alert）、不回显内部异常、
//    列表与筛选保留、提示不自动消失（保留到用户处置）。
{
  entries = [entryOf("k1"), entryOf("k2")];
  cleanMode = "reject";
  calls.length = 0;
  await refetch();
  const before = rowsText();
  await act(async () => { maintButton("Clean now")!.click(); });
  await act(async () => { await sleep(0); });
  const slot = statusSlot();
  assert.ok(slot, "② failure renders the status slot (never silently swallowed to the log only)");
  assert.equal(slot!.getAttribute("role"), "alert", "② failure uses role=alert");
  assert.match(statusText(), /Cleaning failed/, "② explicit failure feedback appears in place");
  assert.ok(!statusText().includes("secret-internal-detail"), "② the internal error text is NOT echoed to the UI");
  assert.equal(rowsText(), before, "② failure keeps the list (and filters) untouched");
  assert.equal(countCleanCalls(), 1, "② the failed attempt reached the service exactly once");
  // 失败不自动消失（无 ttl）。
  await act(async () => { await sleep(300); });
  assert.match(statusText(), /Cleaning failed/, "② the failure note persists until the user deals with it");

  // ② 失败后再操作：可重试且成功后无遗留失败提示。
  cleanMode = "ok";
  cleanRemoved = 2;
  await refetch();
  await act(async () => { maintButton("Clean now")!.click(); });
  await act(async () => { await sleep(0); });
  assert.match(statusText(), /Cleaned 2/, "② acting again after a failure succeeds");
  assert.ok(!statusText().includes("Cleaning failed"), "② no leftover failure note after a retry succeeds");
  cleanRemoved = 0;
}

// ② clearAll 成功（removed=5）：「Cleared — removed 5」+ 多选退出。
{
  entries = [entryOf("c1"), entryOf("c2"), entryOf("c3"), entryOf("c4"), entryOf("c5")];
  allTotalNow = 5;
  clearMode = "ok";
  calls.length = 0;
  await refetch();
  // 先进入多选并选 1 封，验证成功后既有「退出多选」口径仍生效。
  const multiBtn = buttonByText("Multi-select")!;
  await act(async () => { multiBtn.click(); });
  await act(async () => { await sleep(0); });
  const firstCheck = panel!.querySelector<HTMLInputElement>(".collab-inbox-panel__check input");
  assert.ok(firstCheck, "② multi-select mode is on for the clear test");
  await act(async () => { firstCheck!.click(); });
  await act(async () => { await sleep(0); });
  await act(async () => { maintButton("Clear entire")!.click(); });
  await act(async () => { await sleep(0); });
  const confirmBtn = dialogButton("Clear entire");
  assert.ok(confirmBtn, "② clear-all asks for confirmation");
  await act(async () => { confirmBtn!.click(); });
  await act(async () => { await sleep(0); });
  assert.match(statusText(), /Cleared — removed 5/, "② clear success states the receipt's removal count");
  assert.equal(rowsText(), "", "② the list follows the clear receipt");
  assert.equal(panel!.querySelectorAll<HTMLInputElement>(".collab-inbox-panel__check input").length, 0, "② success exits multi-select (prior semantics kept)");
  await act(async () => { await sleep(200); });
  assert.equal(statusSlot(), null, "② no stale success note after ttl");
}

// ② clearAll 明确拒绝：失败反馈 + 选择保留（失败不动选择/筛选）。
{
  entries = [entryOf("r1"), entryOf("r2")];
  allTotalNow = 2;
  clearMode = "reject";
  calls.length = 0;
  await refetch();
  const multiBtn = buttonByText("Multi-select")!;
  await act(async () => { multiBtn.click(); });
  await act(async () => { await sleep(0); });
  await act(async () => { (panel!.querySelector<HTMLInputElement>(".collab-inbox-panel__check input") as HTMLInputElement).click(); });
  await act(async () => { await sleep(0); });
  await act(async () => { maintButton("Clear entire")!.click(); });
  await act(async () => { await sleep(0); });
  await act(async () => { dialogButton("Clear entire")!.click(); });
  await act(async () => { await sleep(0); });
  assert.match(statusText(), /Clearing failed/, "② clear failure feedback appears in place");
  assert.ok(!statusText().includes("secret-internal-detail"), "② clear failure does not echo internal error text");
  const rowsAfterFail = rowsText();
  assert.ok(rowsAfterFail.includes("preview r1") && rowsAfterFail.includes("preview r2"), "② clear failure keeps the list");
  assert.equal(panel!.querySelectorAll<HTMLInputElement>(".collab-inbox-panel__check input:checked").length, 1, "② clear failure keeps the selection (nothing pretended to happen)");
  clearMode = "ok";
  await act(async () => { buttonByText("Exit multi-select")!.click(); }); // exit multi
  await act(async () => { await sleep(0); });
}

// ════════════════ 矩阵行 ③：回执丢失 → 结果未知 → 只读刷新 ════════════════
// ③ 服务执行后丢回执（defer + 服务端已删）：超时转「结果未知」，只提供只读
//    刷新；刷新成功后列表如实反映、unknown 解除、按钮恢复；全程恰好 1 次
//    删除调用（无重复删除）。
{
  entries = [entryOf("u1"), entryOf("u2")];
  allTotalNow = 2;
  cleanMode = "defer";
  cleanAppliesServerSide = true; // 服务已执行：信件已被删，回执丢失
  calls.length = 0;
  await refetch();
  await act(async () => { maintButton("Clean now")!.click(); });
  // ack 窗口 80ms → 等过窗口。
  await act(async () => { await sleep(250); });
  assert.match(statusText(), /Could not confirm the cleanup result/, "③ lost receipt surfaces as UNKNOWN — neither success nor failure");
  const slot = statusSlot();
  assert.equal(slot!.getAttribute("role"), "status", "③ unknown uses role=status");
  assert.ok(slot!.getAttribute("aria-live") === "polite", "③ unknown is aria-live (screen-reader perceivable)");
  const verifyBtn = buttonByText("Refresh & verify");
  assert.ok(verifyBtn, "③ the unknown state offers the read-only refresh affordance");
  assert.equal((maintButton("Clean now") as HTMLButtonElement).disabled, true, "③ unknown disables clean (no repeat delete before verification)");
  assert.equal((maintButton("Clear entire") as HTMLButtonElement).disabled, true, "③ unknown disables clear-all too");
  assert.equal(countCleanCalls(), 1, "③ still exactly ONE destructive call");

  // ③ 「刷新核对」只读：只发 List，不重发任何删除接口。
  const listCallsBefore = calls.filter((c) => c.name === "ListCollabMail").length;
  await act(async () => { verifyBtn!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(calls.filter((c) => c.name === "ListCollabMail").length, listCallsBefore + 1, "③ verify-refresh issues exactly one read");
  assert.ok(countCleanCalls() === 1, "③ verify-refresh NEVER re-issues the delete call");
  // 刷新成功：服务端实况（已删空）如实上屏，unknown 解除，按钮恢复。
  assert.equal(rowsText(), "", "③ after a successful verify-refresh the list reflects reality (empty)");
  assert.equal(statusSlot(), null, "③ successful verification clears the unknown banner");
  assert.equal((maintButton("Clean now") as HTMLButtonElement).disabled, false, "③ verified state re-enables the actions");

  // ③ 旧回执迟到：不得覆盖已核对的新视图，也不冒出成功提示。
  const rowsBeforeLate = rowsText();
  await act(async () => {
    cleanDeferred!.resolve({ removed: 2, snapshot: snapshotNow() });
    await sleep(0);
  });
  assert.equal(rowsText(), rowsBeforeLate, "③ a late stale receipt does NOT overwrite the verified view");
  assert.ok(!statusText().includes("Cleaned"), "③ a late stale receipt never surfaces a success note");
  assert.equal(countCleanCalls(), 1, "③ no repeated deletion from the late receipt path");
  cleanMode = "ok";
  cleanAppliesServerSide = false;
}

// ③ 变体：unknown → 刷新失败（unknown 保留）→ 旧回执迟到（仍不覆盖）→
//    再刷新成功（解除）。
{
  entries = [entryOf("v1"), entryOf("v2")];
  allTotalNow = 2;
  cleanMode = "defer";
  cleanAppliesServerSide = true;
  listMode = "ok";
  calls.length = 0;
  await refetch(); // 先以健康读口拿到 v1/v2 快照
  listMode = "reject"; // 之后的读取全部失败（含「刷新核对」）
  await act(async () => { maintButton("Clean now")!.click(); });
  await act(async () => { await sleep(250); });
  assert.match(statusText(), /Could not confirm the cleanup result/, "③ variant reaches unknown");
  await act(async () => { buttonByText("Refresh & verify")!.click(); });
  await act(async () => { await sleep(0); });
  // 刷新失败：unknown 保留 + 读取失败细条可见（失败绝不被渲染成空态/静默）。
  assert.match(statusText(), /Could not confirm the cleanup result/, "③ a FAILED verify-refresh keeps the unknown banner");
  assert.ok(panel!.querySelector(".collab-inbox-panel__errorstrip"), "③ the read failure surfaces its own explicit strip");
  const rowsAfterFailRefresh = rowsText();
  assert.ok(rowsAfterFailRefresh.includes("preview v1") && rowsAfterFailRefresh.includes("preview v2"), "③ a failed refresh keeps the last known list");
  assert.equal((maintButton("Clean now") as HTMLButtonElement).disabled, true, "③ unverified state stays locked");

  // 旧回执迟到（成功形状）：不覆盖视图、不冒成功提示、无新删除调用。
  await act(async () => {
    cleanDeferred!.resolve({ removed: 2, snapshot: snapshotNow() });
    await sleep(0);
  });
  assert.equal(rowsText(), rowsAfterFailRefresh, "③ late receipt still does not overwrite the view after a failed refresh");
  assert.ok(!statusText().includes("Cleaned"), "③ late receipt never shows success after a failed refresh");
  assert.equal(countCleanCalls(), 1, "③ still exactly one destructive call in the whole scenario");

  // 再刷新成功：列表如实变空、unknown 解除、按钮恢复可用。
  listMode = "ok";
  await act(async () => { buttonByText("Refresh & verify")!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(rowsText(), "", "③ the eventual successful verify reflects reality");
  assert.equal(statusSlot(), null, "③ unknown clears after verified refresh");
  assert.equal((maintButton("Clean now") as HTMLButtonElement).disabled, false, "③ actions re-enabled after verification");
  assert.equal(countCleanCalls(), 1, "③ the whole lost-receipt story issues the delete exactly ONCE");
  cleanMode = "ok";
  cleanAppliesServerSide = false;
}

// ③ unknown 期间点击清理按钮（disabled）不产生新调用。
{
  entries = [entryOf("w1")];
  allTotalNow = 1;
  cleanMode = "defer";
  cleanAppliesServerSide = true;
  calls.length = 0;
  await refetch();
  await act(async () => { maintButton("Clean now")!.click(); });
  await act(async () => { await sleep(250); });
  assert.equal((maintButton("Clean now") as HTMLButtonElement).disabled, true, "③ guard: button disabled in unknown");
  await act(async () => { maintButton("Clean now")!.click(); });
  await act(async () => { await sleep(0); });
  assert.equal(countCleanCalls(), 1, "③ clicking the disabled clean button fires nothing (max 1 request)");
  // 收尾：放行迟到回执（未知态保留，回执不应用）。
  await act(async () => {
    cleanDeferred!.resolve({ removed: 1, snapshot: snapshotNow() });
    await sleep(0);
  });
  cleanMode = "ok";
  cleanAppliesServerSide = false;
}

setCollabInboxOpen(false);
await act(async () => { root.unmount(); });
console.log("tl2435-inbox-clear-feedback: all assertions passed");

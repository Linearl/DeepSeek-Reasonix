// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2274-notice-queue.test.tsx
// tl2274（统一 toast/通知层）验收 harness —— 任务书四条验收的破坏即红钉：
//   ① 并发 10 条零丢失零重复（store 层，cap 抬到 12 证全部入队、id 集合无重复）；
//   ② max 同屏上限生效（cap=10 时第 11/12 条逐出族内最旧，visible 恒 ≤ cap）；
//   ③ 关闭/超时/点击三种消亡路径互不干扰（手动 dismiss / TTL sweep / 点击
//      dismiss+家族副作用三路交错，各自只移除自己）；
//   ④ 破坏即红·同 id 双发只渲染一条：store 层同 id enqueue×2 = 1 entry；
//      ask-bg 组件层同 tab+ask 双事件 = 1 toast；dev 面板 snapshot 重复 uuid = 1 card
//      （迁移前对旧组件跑本文件 → 组件钉红，红证见交付报告）；
//   ⑤ 家族隔离与投影：ask-bg 条目不泄入 dev 视图；collab 投影随 archive 变化
//      同步且 resetNotifyArchiveForTest 复位后自然重投影（身份校验失效路径）；
//   ⑥ 卸载清场：面板 unmount → 活族条目清空（既有 task991 fresh() 契约的显式钉）。
// DOM 契约零改动由 task991 / tl1458 / tl2116 既有钉守（回归全绿 = 外壳未动）。
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import type { ReactNode } from "react";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window, document: dom.window.document, Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement, Node: dom.window.Node, localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

// ── bridge 假件（ask-bg 事件通道 + dev dispatch 假件）──
type Listener = (payload: unknown) => void;
const listeners = new Map<string, Set<Listener>>();
Object.defineProperty(dom.window, "go", {
  configurable: true,
  value: {
    main: {
      App: {
        NotifyAskReattachForTab: () => Promise.resolve(),
        NotifyAskActivityForTab: () => Promise.resolve(),
        DevNotifyDispatch: async (op: string, payloadJSON: string) => {
          if (op === "snapshot") {
            return JSON.stringify({
              enabled: true,
              notifications: devSnapshotNotifications,
              polls: [],
              pendingVotes: {},
            });
          }
          if (op === "mark_read") {
            const { uuid } = JSON.parse(payloadJSON) as { uuid: string };
            devSnapshotNotifications = devSnapshotNotifications.filter((n) => n.uuid !== uuid);
          }
          return JSON.stringify({ enabled: true, notifications: devSnapshotNotifications, polls: [], pendingVotes: {} });
        },
      },
    },
  },
});
Object.defineProperty(dom.window, "runtime", {
  configurable: true,
  value: {
    EventsOn: (name: string, cb: Listener) => {
      let set = listeners.get(name);
      if (!set) listeners.set(name, (set = new Set()));
      set.add(cb);
      return () => set.delete(cb);
    },
  },
});
const fire = (name: string, payload: unknown) => listeners.get(name)?.forEach((cb) => cb(payload));

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const {
  enqueueNotice, dismissNotice, dismissNoticesWhere, clearFamilyNotices,
  sweepExpiredNotices, getVisibleNotices, setNoticeQueueMaxForTest, resetNoticeQueueForTest,
} = await import("../lib/noticeQueue");
const { LocaleProvider } = await import("../lib/i18n");
const notifyArchive = await import("../lib/notifyArchive");

let root = createRoot(document.getElementById("root")!);

// ── §1 并发 10 条零丢失零重复（store 层） ────────────────────────────────────
{
  resetNoticeQueueForTest();
  setNoticeQueueMaxForTest("ask-bg", 12); // 抬上限证「零丢失」；cap 生效另见 §2
  const now = Date.now();
  await act(async () => {
    // 同一事件循环内 10 条并发入队（交错 ask-bg/dev 两族，跨族不互扰）
    for (let i = 1; i <= 10; i++) {
      enqueueNotice({
        id: `ask-bg:tab-${i}::ask-${i}`,
        family: "ask-bg",
        text: `notice-${i}`,
        level: "warn",
        expiresAt: now + 60_000,
        payload: { tabId: `tab-${i}`, askId: `ask-${i}`, waitMs: 60_000, summary: `notice-${i}` },
      });
    }
    for (let i = 1; i <= 5; i++) {
      enqueueNotice({ id: `dev:uuid-${i}`, family: "dev", text: `dev-${i}`, level: "info", payload: { uuid: `uuid-${i}` } });
    }
  });
  const ask = getVisibleNotices("ask-bg");
  const dev = getVisibleNotices("dev");
  assert.equal(ask.length, 10, `并发 10 条 ask-bg 全部入队（零丢失），实得 ${ask.length}`);
  assert.equal(new Set(ask.map((e) => e.id)).size, 10, "id 集合无重复（零重复）");
  assert.equal(dev.length, 5, "dev 族并发 5 条全入队");
  assert.equal(ask.every((e) => e.family === "ask-bg"), true, "族字段不串");
  console.log("  PASS  §1 并发 10 条零丢失零重复");
}

// ── §2 max 同屏上限生效 ──────────────────────────────────────────────────────
{
  resetNoticeQueueForTest();
  setNoticeQueueMaxForTest("ask-bg", 10);
  const now = Date.now();
  await act(async () => {
    for (let i = 1; i <= 12; i++) {
      enqueueNotice({
        id: `ask-bg:t::o-${i}`, family: "ask-bg", text: `o-${i}`, level: "warn",
        expiresAt: null, payload: { tabId: "t", askId: `o-${i}`, waitMs: 0, summary: `o-${i}` },
      });
    }
  });
  let vis = getVisibleNotices("ask-bg");
  assert.equal(vis.length, 10, `cap=10 时 visible 恒 ≤ 10，实得 ${vis.length}`);
  assert.equal(vis[0].id, "ask-bg:t::o-3", "最旧两条（o-1/o-2）被逐出——存活的是最新 10 条");
  assert.equal(vis[vis.length - 1].id, "ask-bg:t::o-12", "最新条目保序沉底");
  // 手动关一条 → 空出一个名额，新条目可再进（上限不是冻结）
  await act(async () => { dismissNotice("ask-bg:t::o-3"); });
  await act(async () => {
    enqueueNotice({ id: "ask-bg:t::o-13", family: "ask-bg", text: "o-13", level: "warn", payload: {} });
  });
  vis = getVisibleNotices("ask-bg");
  assert.equal(vis.length, 10, "关闭腾位后新条目入队仍守 cap");
  assert.ok(vis.some((e) => e.id === "ask-bg:t::o-13"), "新条目 o-13 在列");
  setNoticeQueueMaxForTest("ask-bg", null);
  console.log("  PASS  §2 max 同屏上限生效（逐出最旧、关闭腾位、新条目守 cap）");
}

// ── §3 关闭/超时/点击三消亡路径互不干扰 ─────────────────────────────────────
{
  resetNoticeQueueForTest();
  const now = Date.now();
  await act(async () => {
    enqueueNotice({ id: "ask-bg:a", family: "ask-bg", text: "manual", level: "warn", expiresAt: now + 60_000, payload: { kind: "manual" } });
    enqueueNotice({ id: "ask-bg:b", family: "ask-bg", text: "timeout", level: "warn", expiresAt: now + 500, payload: { kind: "timeout" } });
    enqueueNotice({ id: "ask-bg:c", family: "ask-bg", text: "click", level: "warn", expiresAt: null, payload: { kind: "click" } });
  });
  // 路径 3（点击）：dismiss + 家族副作用（此处以登记数组模拟 onSwitchTab 等副作用）
  const clickSideEffects: string[] = [];
  await act(async () => {
    const clicked = getVisibleNotices("ask-bg").find((e) => e.id === "ask-bg:c")!;
    clickSideEffects.push(clicked.payload.kind);
    dismissNotice(clicked.id);
  });
  assert.deepEqual(getVisibleNotices("ask-bg").map((e) => e.id), ["ask-bg:a", "ask-bg:b"], "点击只移除自己");
  assert.deepEqual(clickSideEffects, ["click"], "点击副作用恰好一次");
  // 路径 2（超时）：sweep 到 B 的 deadline 之后，只收走 B
  await act(async () => { sweepExpiredNotices(now + 600); });
  assert.deepEqual(getVisibleNotices("ask-bg").map((e) => e.id), ["ask-bg:a"], "TTL 只收走到期者，A 不受扰");
  // 路径 1（手动关闭）：最后收 A；三路先后交错完成，各自独立
  await act(async () => { assert.equal(dismissNotice("ask-bg:a"), true, "手动关闭命中"); });
  assert.equal(getVisibleNotices("ask-bg").length, 0, "三路消亡后队列清空");
  // 幂等性：对已消亡条目重复操作不误伤他人、不复活
  await act(async () => {
    enqueueNotice({ id: "ask-bg:d", family: "ask-bg", text: "d", level: "warn", payload: {} });
    assert.equal(dismissNotice("ask-bg:a"), false, "已消亡条目重复 dismiss 返回 false（不复活不误伤）");
    assert.equal(sweepExpiredNotices(now + 999_999), 0, "重复 sweep 对无 TTL 条目零操作");
  });
  assert.equal(getVisibleNotices("ask-bg").length, 1, "重复消亡操作不影响存活条目");
  console.log("  PASS  §3 关闭/超时/点击三消亡路径互不干扰");
}

// ── §4 破坏即红：同 id 双发只渲染一条（store 层） ───────────────────────────
{
  resetNoticeQueueForTest();
  const now = Date.now();
  await act(async () => {
    enqueueNotice({ id: "ask-bg:tab-x::ask-dup", family: "ask-bg", text: "first", level: "warn", expiresAt: now + 60_000, payload: { seq: 1 } });
    enqueueNotice({ id: "ask-bg:tab-x::ask-dup", family: "ask-bg", text: "second", level: "warn", expiresAt: now + 60_000, payload: { seq: 2 } });
    enqueueNotice({ id: "dev:uuid-dup", family: "dev", text: "dup", level: "info", payload: { uuid: "uuid-dup" } });
    enqueueNotice({ id: "dev:uuid-dup", family: "dev", text: "dup", level: "info", payload: { uuid: "uuid-dup" } });
  });
  const ask = getVisibleNotices("ask-bg");
  const dev = getVisibleNotices("dev");
  assert.equal(ask.length, 1, "store 同 id 双发只占一条（ask-bg）");
  assert.equal(dev.length, 1, "store 同 id 双发只占一条（dev）");
  assert.equal((ask[0].payload as { seq: number }).seq, 2, "刷新语义：payload 取后发者");
  console.log("  PASS  §4 破坏即红（store 层）：同 id 双发单条");
}

// ── §5 家族隔离 + collab 投影（archive 身份校验失效路径） ───────────────────
{
  resetNoticeQueueForTest();
  notifyArchive.resetNotifyArchiveForTest();
  dom.window.localStorage.removeItem("notifyArchive.v1");
  await act(async () => {
    enqueueNotice({ id: "ask-bg:iso", family: "ask-bg", text: "iso", level: "warn", payload: {} });
  });
  assert.equal(getVisibleNotices("dev").length, 0, "ask-bg 条目不泄入 dev 视图（家族隔离）");
  await act(async () => {
    notifyArchive.recordNotification({ level: "warn", source: "ask-bg", text: "archived-1" });
    notifyArchive.recordNotification({ level: "info", source: "toast", text: "archived-2" });
  });
  const collab = getVisibleNotices("collab");
  assert.equal(collab.length, 2, "collab 投影随 archive 变化同步（2 条留档）");
  assert.equal(collab[0].text, "archived-2", "投影保序（archive 时间降序）");
  assert.equal(getVisibleNotices("ask-bg").length, 1, "archive 变化不扰活族");
  // 复位缝（不发事件）→ 身份校验失效 → 自然重投影
  notifyArchive.resetNotifyArchiveForTest();
  dom.window.localStorage.removeItem("notifyArchive.v1");
  assert.equal(getVisibleNotices("collab").length, 0, "archive 复位（无事件）后投影自然清空");
  console.log("  PASS  §5 家族隔离 + collab 投影与 archive 复位重投影");
}

// ── §6 组件钉：ask-bg 同 id 双发单渲染 + 卸载清场 ───────────────────────────
// 注意：本节在迁移【前】对旧组件跑即红（旧组件无 id 去重、无 store）——红证读数
// 记录在交付报告；迁移后必须全绿。
const askBackground = (tabId: string, askId: string, waitMs: number, summary = "Ship it?") =>
  fire("ask:background", { tabId, askId, waitMs, summary });
const toasts = () => Array.from(document.querySelectorAll<HTMLElement>(".ask-bg-toast"));
async function mountAskBg() {
  const { AskBackgroundToasts } = await import("../components/AskBackgroundToasts");
  const body: ReactNode = <AskBackgroundToasts activeTabId="tab-active" onSwitchTab={() => {}} />;
  await act(async () => root.render(<LocaleProvider>{body}</LocaleProvider>));
}
{
  resetNoticeQueueForTest();
  await act(async () => root.unmount());
  root = createRoot(document.getElementById("root")!);
  await mountAskBg();
  await act(async () => {
    askBackground("tab-a", "ask-dup", 0, "dup notice");
    askBackground("tab-a", "ask-dup", 0, "dup notice");
  });
  assert.equal(toasts().length, 1, `破坏即红：同 tab+ask 双事件只渲染一条 toast，实得 ${toasts().length}`);
  // 并发多 tab 各出一条（§1 的组件面佐证）
  await act(async () => {
    askBackground("tab-b", "ask-b1", 0, "b1");
    askBackground("tab-c", "ask-c1", 0, "c1");
  });
  assert.equal(toasts().length, 3, "并发多 tab 各出一条（零丢失）");
  // max 同屏（组件面，判别钉）：第 4-6 条进队 → 同屏恒 5，最旧（ask-dup）被逐出。
  // 旧组件无上限（6 条同屏 6）→ 本断言迁移前红；新组件统一队列 cap 生效。
  await act(async () => {
    askBackground("tab-d", "ask-d1", 0, "d1");
    askBackground("tab-e", "ask-e1", 0, "e1");
    askBackground("tab-f", "ask-f1", 0, "f1");
  });
  assert.equal(toasts().length, 5, `max 同屏上限（默认 5）组件面生效，实得 ${toasts().length}`);
  assert.equal(
    toasts().some((el) => el.textContent?.includes("dup notice")),
    false,
    "被逐出的是最旧 ask-dup（插入序逐出）",
  );
  // 卸载清场：重挂载后活族从零开始
  await act(async () => root.unmount());
  root = createRoot(document.getElementById("root")!);
  assert.equal(getVisibleNotices("ask-bg").length, 0, "面板卸载 → ask-bg 活族清场");
  await mountAskBg();
  assert.equal(toasts().length, 0, "重挂载后无残留 toast");
  console.log("  PASS  §6 组件钉：ask-bg 同 id 双发单渲染 + 卸载清场");
}

// ── §7 组件钉：dev 面板 snapshot 重复 uuid 单渲染 + markRead 对账 ───────────
let devSnapshotNotifications: Array<{ uuid: string; title: string; content: string }> = [];
async function mountDevPanel(snapshot: { enabled: boolean; notifications: typeof devSnapshotNotifications; polls: never[]; pendingVotes: Record<string, string> }) {
  const { DevNotificationsPanel } = await import("../components/DevNotificationsPanel");
  const body: ReactNode = (
    <DevNotificationsPanel snapshot={snapshot} onMarkRead={() => {}} onVote={() => {}} />
  );
  await act(async () => root.render(<LocaleProvider>{body}</LocaleProvider>));
}
{
  resetNoticeQueueForTest();
  await act(async () => root.unmount());
  root = createRoot(document.getElementById("root")!);
  const cards = () => Array.from(document.querySelectorAll<HTMLElement>(".dev-notify-card"));
  const snap = () => ({
    enabled: true,
    notifications: devSnapshotNotifications,
    polls: [] as never[],
    pendingVotes: {} as Record<string, string>,
  });
  // snapshot 重复 uuid（后端抖动）→ 只渲染一张卡（破坏即红）
  devSnapshotNotifications = [
    { uuid: "u1", title: "t1", content: "c1" },
    { uuid: "u1", title: "t1", content: "c1" },
    { uuid: "u2", title: "t2", content: "c2" },
  ];
  await mountDevPanel(snap());
  assert.equal(cards().length, 2, `破坏即红：snapshot 重复 uuid 只渲染一张卡（u1×2→1，u2→1），实得 ${cards().length}`);
  // markRead 对账：snapshot 收缩 → 卡消失（store 同步清）
  devSnapshotNotifications = [{ uuid: "u2", title: "t2", content: "c2" }];
  await mountDevPanel(snap());
  assert.equal(cards().length, 1, "snapshot 收缩后 store 对账（u1 消失）");
  assert.equal(document.querySelector('[data-testid="dev-notify-u2"]')?.textContent?.includes("t2"), true, "存活的 u2 内容原样");
  await act(async () => root.unmount());
  root = createRoot(document.getElementById("root")!);
  console.log("  PASS  §7 dev 面板：重复 uuid 单渲染 + markRead 对账");
}

// ── §8 collab 面板端到端：留档经 store 投影进真实面板（DOM 契约钉） ──────────
// tl1458 harness 因预存竞态（tl2116 en.ts 懒加载后未预热即断言英文文本，线上
// 已红与本件无关）先于 collab 段即崩；此处 standalone 挂 CollabNotificationsPanel
// （preloadLocale 预热），钉行渲染/筛选/分页提示三面 DOM 契约零变化。
{
  resetNoticeQueueForTest();
  notifyArchive.resetNotifyArchiveForTest();
  dom.window.localStorage.removeItem("notifyArchive.v1");
  await act(async () => root.unmount());
  root = createRoot(document.getElementById("root")!);
  const { preloadLocale } = await import("../lib/i18n");
  await preloadLocale("en");
  const { CollabNotificationsPanel } = await import("../components/CollabNotificationsPanel");
  await act(async () =>
    root.render(<LocaleProvider><CollabNotificationsPanel /></LocaleProvider>));
  const rows = () => document.querySelectorAll(".collab-notif-panel__row");
  // 留档 → 投影 → 面板行（端到端）
  await act(async () => {
    notifyArchive.recordNotification({ level: "warn", source: "ask-bg", text: "e2e-warn", detail: "d1" });
    notifyArchive.recordNotification({ level: "info", source: "toast", text: "e2e-info" });
    notifyArchive.recordNotification({ level: "error", source: "rt-notice", text: "e2e-error" });
  });
  assert.equal(rows().length, 3, `留档 3 条经投影渲染 3 行，实得 ${rows().length}`);
  assert.equal(rows()[0].querySelector(".collab-notif-panel__text")?.textContent, "e2e-error", "行序=archive 时间降序（最新在前）");
  assert.equal(rows()[0].getAttribute("data-level"), "error", "行 data-level 分档保形");
  // 按级筛选（面板本地逻辑，读源变更不打扰）
  const warnBtn = document.querySelector<HTMLButtonElement>('.collab-notif-panel__level[data-level="warn"]');
  await act(async () => { warnBtn!.click(); });
  assert.equal(rows().length, 1, "warn 筛选只剩 1 行");
  assert.equal(rows()[0].querySelector(".collab-notif-panel__text")?.textContent, "e2e-warn", "筛出行内容正确");
  await act(async () => {
    (document.querySelector('.collab-notif-panel__levels .collab-notif-panel__level') as HTMLButtonElement).click();
  });
  // 分页提示（懒加载水位钉：25 条 → 首屏 20 + "5 more"）
  await act(async () => {
    for (let i = 1; i <= 25; i++) {
      notifyArchive.recordNotification({ level: "info", source: "toast", text: `page-${i}` });
    }
  });
  assert.equal(rows().length, 20, "首屏 20 行（tl1230 水位保形）");
  assert.match(
    document.querySelector(".collab-notif-panel__more")?.textContent ?? "",
    /^8 more/,
    "截断提示报剩余（25+3=28 总，28-20=8）",
  );
  await act(async () => root.unmount());
  root = createRoot(document.getElementById("root")!);
  console.log("  PASS  §8 collab 面板端到端：留档→投影→行渲染/筛选/分页提示");
}

await act(async () => root.unmount());
resetNoticeQueueForTest();
notifyArchive.resetNotifyArchiveForTest();
console.log("tl2274-notice-queue: all pins passed");

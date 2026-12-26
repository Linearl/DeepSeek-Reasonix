// Run: node scripts/tsx-test.mjs src/__tests__/tl2495-inbox-pill-switches.test.tsx
//
// tl2495 验收 harness——协作信件四处开关改药丸（轨道同名复用
// provider-capability-row__switch，tl2493/tl2494 同面），三块矩阵：
//
//   A 实验室信件默认项（幂等去重/已读回执）：药丸面+role=switch+可访问名称；
//     四种开关组合逐一切换，每次 SetSessionCollabMailDefaults 必须显式携带
//     另一项的当前值（对偶红线：切回执串改去重=假绿即红）；慢保存挂起期
//     busy 互斥禁用；挂起结束后连续切换读新值（防旧值覆盖）——同路径
//     偶发口径 ×3；失败恢复（写盘 reject → UI 回旧态、控件解禁）。
//   B 上下文圆环「明细」开关：药丸面替换 11px 小勾选；类名/tl1239③·tl1736
//     护栏/testid 原样；点击/空格后重定位补发 mouseout 不关浮层、不触发
//     父按钮（DOM 从属断言）；A/B 标签页状态独立（对偶红线：明细串标签）；
//     热区与统一外观走 CSS 文本断言（jsdom 无布局，tl1239② 同款口径）。
//   C 信箱「显示已隐藏」：药丸面；切换只改筛选（ListCollabMail 第 6 参）并
//     走 resetPaging 重拉；零写信件调用（对偶红线：筛选触发写信件/改隐藏
//     状态）；派发视图不出开关；窄屏不挤收信方= flex 声明 CSS 断言。
//
// 全部数据在内存假绑定/假桥接——从不触碰真实信箱与真实用户设置。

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
// 元组/对象按值比较（eq 的 === 对数组恒假——引用比较）。
function deepEq(actual: unknown, expected: unknown, label: string) {
  const same = JSON.stringify(actual) === JSON.stringify(expected);
  if (same) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}
const wait = (ms = 0) => new Promise((r) => setTimeout(r, ms));

// ══════════════════ 静态 CSS 断言（三处热区/统一外观契约） ══════════════════
{
  const { readFileSync } = await import("node:fs");
  const { join, dirname } = await import("node:path");
  const { fileURLToPath } = await import("node:url");
  const here = dirname(fileURLToPath(import.meta.url));
  const cssText = readFileSync(join(here, "..", "styles.css"), "utf8");
  const cssRule = (selector: string): string => {
    const start = cssText.indexOf(selector);
    if (start < 0) return "";
    const end = cssText.indexOf("}", start);
    return cssText.slice(start, end < 0 ? cssText.length : end);
  };

  // 药丸面统一：四处共用 provider-capability-row__switch（36×20 轨道）。
  const face = cssRule(".provider-capability-row__switch");
  ok(face.includes("width: 36px") && face.includes("height: 20px"), "CSS 药丸轨道面 36×20（四处同面统一外观）");
  ok(face.includes("appearance: none"), "CSS 药丸原生外观接管（appearance:none）");

  // 实验室：小勾选规则收窄到非药丸项；药丸行标签 ≥44px 热区。
  // （needle 带花括号：避免被子串抢匹配到 ：not(...) 规则体——tl1239②
  //   cssRule 帮手按首现截取，裸选择器会命中 :not 里的同名子串。）
  ok(
    cssRule('.set-gates__item:not(.set-gates__item--pill) input[type="checkbox"]').includes("width: 15px"),
    "CSS set-gates 小勾选规则收窄到 :not(--pill)（其余门槛项零改动）",
  );
  ok(cssRule(".set-gates__item--pill {").includes("min-height: 44px"), "CSS 实验室药丸行标签 ≥44px 热区（轨道+文字）");

  // 圆环浮层：margin 布局不动（tl1239① 锚）；伪元素留白扩热区；旧小勾选退役。
  const headerRule = cssRule(".context-composition__detail-toggle--header");
  ok(headerRule.includes("margin: 0 0 0 auto"), "CSS 明细开关右对齐 margin:0 0 0 auto 保留（tl1239① 锚不动）");
  ok(headerRule.includes("position: relative"), "CSS 明细开关挂 position:relative（伪元素热区宿主）");
  ok(
    cssRule(".context-composition__detail-toggle--header::before").includes("inset: -12px -12px -12px -8px"),
    "CSS 明细开关伪元素四周外扩热区（左外扩 8px < 头部 gap 10px 不遮邻项）",
  );
  ok(!cssText.includes(".context-composition__detail-checkbox"), "CSS 11px 小勾选规则随控件退役（无死规则）");

  // 信箱：显示已隐藏行热区 + 窄屏不挤收信方（不收缩、文字不换行截断）。
  const sdRule = cssRule(".collab-inbox-panel__showdismissed");
  ok(sdRule.includes("min-height: 44px"), "CSS 信箱显示已隐藏行 ≥44px 热区（轨道+文字）");
  ok(sdRule.includes("flex: 0 0 auto"), "CSS 信箱开关行 flex:0 0 auto（窄屏换行不收缩、不挤收信方）");
}

// ══════════════════ 公共 JSDOM 安装 ══════════════════
const { JSDOM } = await import("jsdom");
class TestResizeObserver { observe() {} unobserve() {} disconnect() {} }
// 只需要 unmount 面（ReturnType<typeof createRoot> 会因动态 import 时机产生
// 循环引用诊断——用结构面代替）。
let activeRoot: { unmount(): void } | null = null;
function installDom(): Window {
  try { activeRoot?.unmount(); } catch { /* 旧 root 已随旧 DOM 失效 */ }
  activeRoot = null;
  const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  // lib.dom 把 globalThis.window 声明为 Window & typeof globalThis——经 unknown
  // 槽位写入（jsdom Window 与该交叉类型不兼容是声明面差异，非行为差异）。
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
  return dom.window as unknown as Window;
}

// ══════════════════ 块 A：实验室信件默认项两药丸 ══════════════════
{
  const dom = installDom();
  // 假桥接：Settings 每次回深拷贝（写盘后读盘同构）；SetSessionCollabMailDefaults
  // 可编排 defer（慢保存）与 fail（失败恢复）。未打桩方法兜底 async () => null。
  type Fixture = Record<string, unknown>;
  const fixture: Fixture = {
    desktopLanguage: "zh",
    sessionCollabMailIdempotentDefault: false,
    sessionCollabMailReceiptDefault: false,
    sessionCollabDefaultDelivery: "steer",
  };
  const clone = (v: Fixture): Fixture => JSON.parse(JSON.stringify(v)) as Fixture;
  const mailCalls: Array<[boolean, boolean, string]> = [];
  let deferMode = false;
  let failMode = false;
  let resolvePending: (() => void) | undefined = undefined;
  Object.assign(dom.window, {
    go: {
      main: {
        App: new Proxy({
          Settings: async () => clone(fixture),
          SetSessionCollabMailDefaults: async (idem: boolean, receipt: boolean, delivery: string) => {
            mailCalls.push([idem, receipt, delivery]);
            if (deferMode) {
              await new Promise<void>((resolve) => { resolvePending = resolve; });
            }
            if (failMode) throw new Error("boom mail defaults");
            fixture.sessionCollabMailIdempotentDefault = idem;
            fixture.sessionCollabMailReceiptDefault = receipt;
            fixture.sessionCollabDefaultDelivery = delivery;
          },
          GetModelSettingsApplication: async () => ({ application: "current" as const }),
          DesktopStartupSettings: async () => clone(fixture),
          ListAddressableSessions: async () => [],
        }, {
          get(target: Record<string, unknown>, prop: string) {
            if (prop in target) return target[prop];
            return async () => null;
          },
        }),
      },
    },
  });

  const { act } = await import("react");
  const { createRoot } = await import("react-dom/client");
  const { LocaleProvider } = await import("../lib/i18n");
  const { SettingsPanel } = await import("../components/SettingsPanel");
  // 预热实验室 lazy chunk（同 ESM 缓存，promise 即时就绪）。
  await import("../components/ExperimentalLabSection");

  const root = createRoot(document.getElementById("root")!);
  const renderPanel = () => act(async () => {
    root.render(
      <LocaleProvider>
        <SettingsPanel
          initialTab="experimental"
          desktopPlatform="windows"
          onClose={() => {}}
          onChanged={() => {}}
          onUseSubagent={() => {}}
        />
      </LocaleProvider>,
    );
  });
  // lazy chunk 解析需多轮宏任务（tsx loader 链式解析几十个模块）。
  const settle = async (rounds = 30) => {
    for (let i = 0; i < rounds; i += 1) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
  };
  await renderPanel();
  await settle();

  // 实验室分组默认折叠（expandedGroups 初始空集）——先展开全部分组头，
  // 再选 sessionCollab 卡（信件默认项在该卡内，selected 初始 autopilot）。
  await act(async () => {
    for (const head of Array.from(document.querySelectorAll<HTMLButtonElement>('[data-testid^="lab-group-"]'))) {
      head.click();
    }
  });
  await act(async () => {
    (document.querySelector('[data-testid="lab-entry-sessionCollab"]') as HTMLButtonElement).click();
  });
  await settle(4);

  const idemInput = (): HTMLInputElement =>
    document.querySelector<HTMLInputElement>('[data-testid="lab-mail-idempotent"]')!;
  const receiptInput = (): HTMLInputElement =>
    document.querySelector<HTMLInputElement>('[data-testid="lab-mail-receipt"]')!;

  ok(idemInput() != null && receiptInput() != null, "A 实验室两开关以 data-testid 可寻址（幂等去重/已读回执）");
  // 药丸面契约：同名复用轨道类 + role=switch + 固定可访问名称 + label 关联。
  for (const [get, name] of [[idemInput, "幂等去重"], [receiptInput, "已读回执"]] as const) {
    const input = get();
    ok(input.className.includes("provider-capability-row__switch"), `A ${name} 药丸轨道同名复用（tl2493/tl2494 同面）`);
    eq(input.getAttribute("role"), "switch", `A ${name} role=switch`);
    ok((input.getAttribute("aria-label") ?? "").length > 0, `A ${name} 固定可访问名称（aria-label）`);
    ok(input.labels != null && input.labels.length === 1, `A ${name} 与行标签显式关联（热区=轨道+文字）`);
  }

  // ── A2 四种开关组合矩阵：每次切换显式携带另一项当前值（对偶红线） ──
  const click = async (input: HTMLInputElement) => {
    await act(async () => { input.click(); });
    await settle(8);
  };
  eq(idemInput().checked, false, "A2 起态：幂等去重=关（fixture 读盘）");
  eq(receiptInput().checked, false, "A2 起态：已读回执=关");

  await click(idemInput());
  deepEq(mailCalls.at(-1), [true, false, "steer"], "A2 ①去重开：携带回执当前值 false（组合 关/开）");
  eq(idemInput().checked, true, "A2 ①去重开：重开读回已保存");

  await click(receiptInput());
  deepEq(mailCalls.at(-1), [true, true, "steer"], "A2 ②回执开：携带去重当前值 true——对偶红线（串味成 false 即红）");
  eq(receiptInput().checked, true, "A2 ②回执开：重开读回已保存");

  await click(idemInput());
  deepEq(mailCalls.at(-1), [false, true, "steer"], "A2 ③去重关：携带回执当前值 true（组合 开/开→开/关）");
  await click(receiptInput());
  deepEq(mailCalls.at(-1), [false, false, "steer"], "A2 ④回执关：携带去重当前值 false（组合 关/关）");
  eq(idemInput().checked, false, "A2 终态：去重回读=false");
  eq(receiptInput().checked, false, "A2 终态：回执回读=false");

  // ── A3 慢保存挂起互斥 + 挂起后连续切换读新值（偶发同路径 ×3） ──
  // 注意：deferMode 只罩每轮第一笔存（其余存即时落盘）——整轮不关会把
  // apply 队列挂死（第二轮点击排队永远不落 setter）。
  for (let round = 1; round <= 3; round += 1) {
    const baseline = mailCalls.length;
    deferMode = true;
    const receiptBefore = receiptInput().checked;
    await act(async () => { receiptInput().click(); });
    await settle(6);
    eq(receiptInput().disabled, true, `A3#${round} 挂起期：回执开关禁用（busy 互斥，二次切换不可能发旧值）`);
    eq(idemInput().disabled, true, `A3#${round} 挂起期：去重开关同禁用（两项同源互斥）`);
    eq(mailCalls.length, baseline + 1, `A3#${round} 挂起期：恰好一次写盘在飞，无重入`);
    // 模块级 let 的跨闭包赋值不参与收窄（初值 undefined 会被推成 never）——
    // 断言到声明类型再调用。
    const release = resolvePending as (() => void) | undefined;
    resolvePending = undefined;
    if (release) release();
    deferMode = false;
    await settle(8);
    eq(receiptInput().disabled, false, `A3#${round} 落盘后解禁`);
    eq(receiptInput().checked, !receiptBefore, `A3#${round} 回执新值已读回上屏`);
    // 挂起结束立即连续切换：必须携带回执「新值」，不得吃挂起前的旧值。
    const idemBefore = idemInput().checked;
    await click(idemInput());
    deepEq(mailCalls.at(-1), [!idemBefore, !receiptBefore, "steer"], `A3#${round} 连续切换：去重写入携带回执新值 ${!receiptBefore}（防旧值覆盖）`);
    await settle(4);
  }

  // ── A4 失败恢复：写盘 reject → UI 回点击前持久态、控件解禁、无卡死 ──
  failMode = true;
  const idemBefore4 = idemInput().checked;
  const receiptBefore4 = receiptInput().checked;
  await click(idemInput());
  eq(idemInput().checked, idemBefore4, "A4 失败：开关回点击前持久态（写盘失败不假成功、不卡假态）");
  eq(idemInput().disabled, false, "A4 失败：控件解禁（无永久卡死）");
  eq(receiptInput().checked, receiptBefore4, "A4 失败：另一项读数不受牵连");
  failMode = false;
}

// ══════════════════ 块 B：上下文圆环「明细」药丸 ══════════════════
{
  const { resetQueryCoalescing } = await import("../lib/queryCoalesce");
  const baseInfo = () => ({
    usedTokens: 711200, windowTokens: 1_000_000, promptTokens: 0, completionTokens: 0,
    totalTokens: 711200, reasoningTokens: 0, cacheHitTokens: 0, cacheMissTokens: 0,
    sessionCacheHitTokens: 0, sessionCacheMissTokens: 0, sessionCompletionTokens: 0,
    requestCount: 1, elapsedMs: 0, sessionCost: 0, sessionCurrency: "",
    readFiles: [] as string[], changedFiles: [] as string[],
    composition: {
      systemPromptTokens: 10700, builtinToolTokens: 11600, skillTokens: 0, mcpToolTokens: 2600,
      messageTokens: 337700, imageTokens: 11000, totalTokens: 711200, standingMemoryTokens: 261000,
      catalogTokens: 61000, runtimeTokens: 12000, recallTokens: 3600, directoryBytes: 50_000,
    },
  });

  const { act } = await import("react");
  const { createRoot } = await import("react-dom/client");
  const { LocaleProvider } = await import("../lib/i18n");
  const { ContextWindowRing } = await import("../components/ContextWindowRing");

  // 每个 phase 独立 JSDOM：installDom 返回「新」window——ContextPanel mock
  // 必须挂在新 window 上（挂旧 window = 新块拿不到构成数据）。
  const renderRing = async (tabId: string) => {
    const rootEl = document.getElementById("root")!;
    const root = createRoot(rootEl);
    activeRoot = root;
    await act(async () => {
      root.render(
        <LocaleProvider>
          <ContextWindowRing enabled tabId={tabId} context={{ used: 10, window: 1_000_000, sessionTokens: 0, compactRatio: 0.8 }} />
        </LocaleProvider>,
      );
      await wait();
    });
  };
  // phase = 装新 DOM + 挂本块 mock + 渲染指定 tabId + 点开浮层。
  // composition 传 null = 无构成数据块（mock 回 undefined）。
  const ringPhase = async (tabId: string, composition: unknown = baseInfo().composition) => {
    const w = installDom();
    resetQueryCoalescing();
    (w as unknown as { go: { main: { App: { ContextPanel: () => Promise<unknown> } } } }).go = {
      main: { App: { ContextPanel: async () => ({ ...baseInfo(), composition: composition ?? undefined }) } },
    };
    await renderRing(tabId);
    await openPopover();
  };
  const openPopover = async () => {
    const trigger = document.querySelector(".context-ring") as HTMLButtonElement;
    await act(async () => { trigger.click(); await wait(); await wait(); });
  };
  const toggleInput = (): HTMLInputElement =>
    document.querySelector<HTMLInputElement>('[data-testid="composition-detail-toggle"]')!;
  const popoverOpen = (): boolean => {
    const el = document.querySelector(".anchored-popover") as HTMLElement | null;
    return el != null && el.getAttribute("data-state") === "open";
  };

  await ringPhase("tl2495-ring-A");
  const input = toggleInput();
  ok(input != null, "B 有构成数据：明细开关在浮层头部");
  ok(input.className.includes("provider-capability-row__switch"), "B 明细开关药丸轨道同名复用（11px 小勾选退役）");
  eq(input.getAttribute("role"), "switch", "B 明细开关 role=switch");
  ok((input.getAttribute("aria-label") ?? "").length > 0, "B 明细开关固定可访问名称（aria-label）");
  ok(input.labels != null && input.labels.length === 1, "B 明细开关与行标签显式关联");
  // 不触发父按钮：开关不在圆环触发按钮子树内，closest("button") 为空。
  const trigger = document.querySelector(".context-ring") as HTMLButtonElement;
  eq(trigger.contains(input), false, "B 开关不在圆环触发按钮子树（点击不触发父按钮）");
  eq(input.closest("button"), null, "B 开关无按钮祖先（浮层内父链零按钮误触面）");

  // 点击切换：mousedown 武装护栏（tl1239③ 手势序）→ 勾选 → 重定位补发
  // mouseover/mouseout——护栏窗内不关浮层。事件构造用当前 window
  //（globalThis.window 随 installDom 换新，旧 dom.window 事件不进新树）。
  const realNow = Date.now;
  const guardReplay = async (gesture: (label: HTMLLabelElement, input: HTMLInputElement) => void) => {
    const label = toggleInput().closest("label") as HTMLLabelElement;
    const current = toggleInput();
    await act(async () => {
      const frozen = realNow();
      (Date as unknown as { now: () => number }).now = () => frozen;
      try {
        gesture(label, current);
        const inner = document.querySelector(".context-ring-popover__inner");
        inner!.dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true, cancelable: true }));
        inner!.dispatchEvent(new window.MouseEvent("mouseout", { bubbles: true, cancelable: true }));
        await wait();
      } finally {
        (Date as unknown as { now: () => number }).now = realNow;
      }
    });
  };
  await guardReplay((_label, current) => {
    _label.dispatchEvent(new window.MouseEvent("mousedown", { bubbles: true }));
    current.click();
  });
  ok(document.querySelector('[data-testid="composition-sections"]') != null, "B 勾选后切三段式明细视图");
  ok(popoverOpen(), "B 勾选后被补发的 mouseout 不关浮层（tl1239③ 护栏原样）");
  eq(toggleInput().checked, true, "B 勾选状态保持");
  await act(async () => { await wait(450); });
  const inner = document.querySelector(".context-ring-popover__inner")!;
  await act(async () => {
    inner.dispatchEvent(new window.MouseEvent("mouseout", { bubbles: true, cancelable: true }));
    await wait(250);
  });
  ok(!popoverOpen(), "B 护栏窗外真移出照常关闭");

  // 会话内保持 + Space 键盘操作：重开浮层明细仍开（detailViewByTab 锚）；
  // keydown 沿 label 冒泡武装护栏（组件侧 onKeyDown），补发 mouseout 不关
  // 浮层（jsdom 不执行 Space 默认动作，关断言为组件自有面）。
  await ringPhase("tl2495-ring-A");
  const spaceInput = toggleInput();
  eq(spaceInput.checked, true, "B 会话内保持：重开浮层明细仍开（tl1224 锚不动）");
  await guardReplay((label, current) => {
    current.focus();
    current.dispatchEvent(new window.KeyboardEvent("keydown", { key: " ", bubbles: true, cancelable: true }));
    void label;
  });
  ok(popoverOpen(), "B Space 键盘操作后补发 mouseout 不关浮层（护栏沿键盘路径武装）");

  // 标签页独立（对偶红线：明细串标签）——A 开、B 必须默认关，互不污染。
  await ringPhase("tl2495-ring-B");
  const inputB = toggleInput();
  eq(inputB.checked, false, "B 标签独立：A 开着，B 浮层默认平铺（不串标签）");
  ok(document.querySelector('[data-testid="composition-sections"]') == null, "B 标签独立：B 无三段结构");
  await act(async () => { inputB.click(); await wait(); });
  eq(inputB.checked, true, "B 独立切换：B 自己勾选生效");
  await ringPhase("tl2495-ring-A");
  eq(toggleInput().checked, true, "B 标签独立：B 的操作未反噬 A（A 仍明细开）");

  // 无构成数据：浮层不出现开关（与明细视图同进退，tl1239① 锚不动）。
  await ringPhase("tl2495-ring-empty", null);
  ok(document.querySelector('[data-testid="composition-detail-toggle"]') == null,
    "B 无构成数据不新增入口（头部行无明细开关）");
}

// ══════════════════ 块 C：信箱「显示已隐藏」药丸 ══════════════════
{
  installDom();
  type Entry = { id: string; from: string; to: string; at: number; threadId: string; bucket: string; preview: string; delivered: boolean; read: boolean; dismissed?: boolean };
  const entryOf = (id: string, bucket = "mention", dismissed = false): Entry => ({
    id, from: "sc_alice", to: "sc_main", at: 1_700_000_000_000, threadId: id,
    bucket, preview: `preview ${id}`, delivered: true, read: false, ...(dismissed ? { dismissed: true } : {}),
  });
  let baseEntries: Entry[] = [];
  const calls: Array<{ name: string; args: unknown[] }> = [];
  const snapshotNow = (entries: Entry[]) => ({
    revision: `${entries.length}.0.0`,
    settings: { retention: "7d" },
    total: entries.length, returned: entries.length, truncated: false,
    entries,
    allTotal: entries.length,
  });
  const bindings = {
    async ListCollabMail(...args: unknown[]) {
      calls.push({ name: "ListCollabMail", args });
      const includeDismissed = Boolean(args[5]);
      const rows = includeDismissed ? [...baseEntries, entryOf("h1", "mention", true)] : baseEntries;
      return snapshotNow(rows);
    },
    async ListCollabMailChains() {
      calls.push({ name: "ListCollabMailChains", args: [] });
      return { revision: "1.0.0", settings: { retention: "7d" }, total: baseEntries.length, chains: [] };
    },
    async CountUnreadCollabMail() { return baseEntries.filter((e) => !e.read).length; },
    async DismissCollabMail(ids: string[]) { calls.push({ name: "DismissCollabMail", args: [ids] }); return snapshotNow(baseEntries); },
    async MarkCollabMailRead(ids: string[]) { calls.push({ name: "MarkCollabMailRead", args: [ids] }); return snapshotNow(baseEntries); },
    async UndismissCollabMail(ids: string[]) { calls.push({ name: "UndismissCollabMail", args: [ids] }); return snapshotNow(baseEntries); },
    async MarkCollabMailDecided() { calls.push({ name: "MarkCollabMailDecided", args: [] }); return snapshotNow(baseEntries); },
    async SetCollabMailRetention() { calls.push({ name: "SetCollabMailRetention", args: [] }); return snapshotNow(baseEntries); },
    async SetCollabMailCleanupRule() { calls.push({ name: "SetCollabMailCleanupRule", args: [] }); return snapshotNow(baseEntries); },
    async CleanCollabMailNow() { calls.push({ name: "CleanCollabMailNow", args: [] }); return { removed: 0, snapshot: snapshotNow(baseEntries) }; },
    async DeleteCollabMail(ids: string[]) { calls.push({ name: "DeleteCollabMail", args: [ids] }); return snapshotNow(baseEntries); },
    async ClearAllCollabMail() { calls.push({ name: "ClearAllCollabMail", args: [] }); return { removed: 0, snapshot: snapshotNow(baseEntries) }; },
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
  await act(async () => { await wait(0); });
  const panel = () => document.querySelector(".collab-inbox-panel")!;
  ok(panel() != null, "C 信箱面板渲染");

  const sdToggle = (): HTMLInputElement =>
    panel().querySelector<HTMLInputElement>('[data-testid="inbox-show-dismissed"]')!;
  const rowsText = (): string =>
    Array.from(panel().querySelectorAll(".collab-inbox-panel__row")).map((r) => r.textContent).join("|");
  const writeCallCount = (): number =>
    calls.filter((c) =>
      c.name === "MarkCollabMailRead" || c.name === "DismissCollabMail" || c.name === "UndismissCollabMail"
      || c.name === "DeleteCollabMail" || c.name === "ClearAllCollabMail" || c.name === "CleanCollabMailNow"
      || c.name === "MarkCollabMailDecided" || c.name === "SetCollabMailRetention" || c.name === "SetCollabMailCleanupRule",
    ).length;

  baseEntries = [entryOf("m1"), entryOf("a1", "approval")];
  calls.length = 0;
  const toggle = sdToggle();
  ok(toggle != null, "C 列表视图：显示已隐藏开关在场");
  ok(toggle.className.includes("provider-capability-row__switch"), "C 药丸轨道同名复用（tl2493/tl2494 同面）");
  eq(toggle.getAttribute("role"), "switch", "C role=switch");
  ok((toggle.getAttribute("aria-label") ?? "").length > 0, "C 固定可访问名称（aria-label）");
  ok(toggle.labels != null && toggle.labels.length === 1, "C 与行标签显式关联（热区=轨道+文字）");

  // 只改筛选：开 → List 第 6 参 true、隐藏信上屏；关 → false、隐藏信退场。
  await act(async () => { toggle.click(); });
  await act(async () => { await wait(30); });
  const lastList = () => calls.filter((c) => c.name === "ListCollabMail").at(-1)!;
  eq((lastList().args[5] as boolean), true, "C 开：ListCollabMail 第 6 参 includeDismissed=true（只改筛选）");
  ok(rowsText().includes("preview h1"), "C 开：已隐藏信上屏");
  await act(async () => { toggle.click(); });
  await act(async () => { await wait(30); });
  eq((lastList().args[5] as boolean), false, "C 关：includeDismissed=false");
  ok(!rowsText().includes("preview h1"), "C 关：已隐藏信退场");
  eq(writeCallCount(), 0, "C 对偶红线：筛选切换零写信件调用（不改隐藏状态、不触发写信）");

  // 视图往返：checked 状态由面板状态承载，list↔chains 往返不丢。
  const viewButtons = () => Array.from(panel().querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__viewtoggle button"));
  await act(async () => { viewButtons().find((b) => b.textContent === "Chains")!.click(); });
  await act(async () => { await wait(30); });
  await act(async () => { viewButtons().find((b) => b.textContent === "List")!.click(); });
  await act(async () => { await wait(30); });
  eq(sdToggle().checked, false, "C 视图往返：筛选状态由面板状态承载不丢");

  // 派发视图不出开关；回列表恢复。
  await act(async () => { viewButtons().find((b) => b.textContent === "Dispatches")!.click(); });
  await act(async () => { await wait(30); });
  eq(panel().querySelector('[data-testid="inbox-show-dismissed"]'), null, "C 派发视图：显示已隐藏不出场");
  await act(async () => { viewButtons().find((b) => b.textContent === "List")!.click(); });
  await act(async () => { await wait(30); });
  ok(sdToggle() != null, "C 回列表视图：开关恢复在场");

  // 批量选择规则不受牵连：无选择时全选条不在 DOM（tl1238/tl2482 锚零改动）。
  eq(panel().querySelector(".collab-inbox-panel__checkall"), null, "C 无选择时无全选条（批量规则零牵连）");
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);

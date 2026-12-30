// Run: node scripts/tsx-test.mjs src/__tests__/tl2596-draft-rewrite-style.test.tsx
//
// tl2596 —「草稿优化」正下方新增「改写风格」四选一单选（默认 /
// 土豆姐（Lauren Tan）/ Peter Steinberger / Matt Pocock）。本文件是常驻护栏：
//  [1] 布局双源：yaml 与内置默认同构同值地携带 draftRewriteStyle 成员行
//      （档位推荐、labelKey 三语可解析、resolveLabLayout 零警告、灯键派生
//      draftRewriteStyleNonDefault 两侧同笔）；
//  [2] 档位注册：前端档位表 + Go 渲染表两侧共享同档（562 双侧一致口径）；
//  [3] 灯谓词：缺省/非法值不亮，非默认风格亮（outputStyleActive 同款语义）；
//  [4] 设置面行源码钉：行存在且恰一行（621 单徽章）、读自己的键、写自己的
//      setter（SetExperimentalDraftRewriteStyle）、四选项恰好
//      ""/lauren_tan/peter_steinberger/matt_pocock、行位于草稿优化正下方、
//      选风格绝不触碰「草稿优化」布尔开关；
//  [5] 双视图 readback：启动快照与全量设置两处各恰好一次同表达式赋值；
//  [6] 桥接与 mock 声明在册；改写请求桥（RewriteDraftForTab/ForChannel）
//      签名不变——风格由 Go 侧请求时现读已保存配置，前端不传风格；
//  [7] 三语文案：本键组 11 键三语在册；
//  [8] DOM 级：真实 SettingsPanel 挂载 → 视图布局卡 → 单选行渲染读回、
//      打开菜单恰四项、选中 lauren_tan 走自己的 setter 且开关零写入。

import * as React from "react"; // tsconfig exclude 了 __tests__，tsx 对本文件走 classic JSX——必须显式绑定 React
import { registerHooks } from "node:module";

// SettingsPanel import 图带 vite 资源约定（.css / ?raw yaml / ?url 样式常量），
// tsx-runner 不认——resolve 层就地内联（tl1179 同款）。
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".css")) {
      return { url: "data:text/javascript,export default {};", shortCircuit: true };
    }
    if (specifier.endsWith("?raw")) {
      const resolved = nextResolve(specifier.slice(0, -"?raw".length), context);
      const text = readFileSync(fileURLToPath(resolved.url), "utf8");
      return { url: `data:text/javascript,export default ${encodeURIComponent(JSON.stringify(text))};`, shortCircuit: true };
    }
    if (specifier.endsWith("?url")) {
      const resolved = nextResolve(specifier, context);
      return { url: `data:text/javascript,export default ${encodeURIComponent(JSON.stringify(resolved.url))};`, shortCircuit: true };
    }
    return nextResolve(specifier, context);
  },
});

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const match = Object.is(actual, expected);
  if (!match) process.stdout.write(`        expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
  ok(match, label);
}

const here = fileURLToPath(new URL(".", import.meta.url));
const srcRoot = `${here}../`;
const read = (rel: string) => readFileSync(`${srcRoot}${rel}`, "utf8");
/** 剥行注释：只认「行首（可缩进）//」，不误伤字符串里的 https://。 */
const stripLineComments = (text: string) => text.replace(/^[ \t]*\/\/.*$/gm, "");
const tsCode = (text: string) => stripLineComments(text);

console.log("\ntl2596 草稿优化改写风格四选一单选");

// ── [1] 布局双源 ────────────────────────────────────────────────────────
const yamlSrc = read("lab/lab-layout.yaml");
const labDefaultSrc = read("lab/labLayoutDefault.ts");
{
  const { resolveLabLayout, findLabEntry, findLabEntryIdByQuery } = await import("../lab/labLayout");
  const { LAB_LAYOUT_DEFAULT_DATA } = await import("../lab/labLayoutDefault");
  const { LAB_PANE_IDS } = await import("../lab/labPaneRegistry");
  const { preloadLocale, tFor } = await import("../lib/i18n");
  for (const locale of ["zh", "en", "zh-TW"] as const) await preloadLocale(locale);

  const resolved = resolveLabLayout(yamlSrc, { allowedEntryIds: LAB_PANE_IDS });
  ok(resolved.source === "yaml" && resolved.warnings.length === 0,
    `shipped lab-layout.yaml passes resolution (source=${resolved.source}, warnings=${JSON.stringify(resolved.warnings)})`);
  const yamlEntry = findLabEntry(resolved.layout, "viewLayout");
  const defEntry = LAB_LAYOUT_DEFAULT_DATA.groups.flatMap((g) => g.entries).find((e) => e.id === "viewLayout");
  ok(yamlEntry !== undefined && defEntry !== undefined, "viewLayout card exists in both layout sources");
  const yamlMembers = (yamlEntry?.members ?? []).map((m) => m.id);
  const defMembers = (defEntry?.members ?? []).map((m) => m.id);
  eq(JSON.stringify(yamlMembers), JSON.stringify(defMembers), "yaml and default layout agree on the viewLayout member list (dual-source sync)");
  ok(yamlMembers.includes("draftRewriteStyle"), "draftRewriteStyle member row present");

  const yamlIdx = yamlMembers.indexOf("draftRewriteStyle");
  const defIdx = defMembers.indexOf("draftRewriteStyle");
  ok(yamlIdx > 0 && yamlMembers[yamlIdx - 1] === "draftRewrite" && defIdx > 0 && defMembers[defIdx - 1] === "draftRewrite",
    "the style row sits directly under the draft-rewrite row (task-book hard boundary)");
  const yamlStyle = (yamlEntry?.members ?? []).find((m) => m.id === "draftRewriteStyle");
  const defStyle = (defEntry?.members ?? []).find((m) => m.id === "draftRewriteStyle");
  eq(yamlStyle?.tier, "recommended", "yaml style row tier is recommended");
  eq(defStyle?.tier, "recommended", "default-layout style row tier is recommended");
  eq(yamlStyle?.labelKey, "settings.draftRewriteStyle", "yaml labelKey points at the tl2596 key group");
  eq(defStyle?.labelKey, "settings.draftRewriteStyle", "default labelKey points at the tl2596 key group");

  // 灯键两侧同笔：只取 viewLayout 条目自己的 onKeys（整文件首匹配会吃别的卡）。
  const yamlOn = /- id: viewLayout[\s\S]*?onKeys: \[([^\]]*)\]/.exec(yamlSrc)?.[1]?.split(",").map((s) => s.trim()) ?? [];
  const defOn = /id: "viewLayout"[\s\S]*?onKeys: \[([^\]]*)\]/.exec(labDefaultSrc)?.[1]?.split(",").map((s) => s.trim().replaceAll('"', "")) ?? [];
  ok(yamlOn.includes("draftRewriteStyleNonDefault"), "yaml viewLayout onKeys carry the derived style light key");
  ok(defOn.includes("draftRewriteStyleNonDefault"), "default layout onKeys carry the derived style light key");
  eq(yamlOn.indexOf("draftRewriteStyleNonDefault"), yamlOn.indexOf("experimentalDraftRewrite") + 1,
    "yaml: the derived light key follows the draft-rewrite key");
  eq(defOn.indexOf("draftRewriteStyleNonDefault"), defOn.indexOf("experimentalDraftRewrite") + 1,
    "default: the derived light key follows the draft-rewrite key");

  // 搜索：三语行名与 id 都命中视图布局卡（成员行自动进搜索词表）。
  for (const [locale, query] of [["zh", "改写风格"], ["zh-TW", "改寫風格"], ["en", "Rewrite style"], ["en", "draftRewriteStyle"]] as const) {
    eq(findLabEntryIdByQuery(resolved.layout, query, tFor(locale)), "viewLayout",
      `lab search "${query}" (${locale}) hits the viewLayout card`);
  }
}

// ── [2] 档位注册两侧共享 ────────────────────────────────────────────────
{
  const { EXPERIMENT_FEATURE_TIERS } = await import("../lib/experimentTiers");
  eq(EXPERIMENT_FEATURE_TIERS.draftRewriteStyle, "recommended", "frontend tier register: draftRewriteStyle = recommended");
  const goRender = read("../../../internal/config/render.go");
  ok(/\{"draftRewriteStyle", LabTierRecommended, \[\]string\{"experimental_draft_rewrite_style"\}, "ui"\}/.test(goRender),
    "Go render.go carries the shared draftRewriteStyle entry (recommended/ui)");
}

// ── [3] 灯谓词 ──────────────────────────────────────────────────────────
{
  const { LAB_LIGHT_KEYS } = await import("../lab/labLightKeys");
  const pred = (LAB_LIGHT_KEYS as Record<string, (s: unknown) => boolean>).draftRewriteStyleNonDefault;
  ok(typeof pred === "function", "draftRewriteStyleNonDefault predicate registered in labLightKeys");
  eq(pred({ experimentalDraftRewriteStyle: "" }), false, "empty style does not light the card");
  eq(pred({}), false, "missing field (fresh install) does not light the card");
  eq(pred({ experimentalDraftRewriteStyle: "lauren_tan" }), true, "a non-default style lights the card");
  // 注：快照侧已 Normalize（Go 视图填充折回非法值），谓词只见合法值——
  // 「非空即亮」在此前提下与「非默认风格即亮」逐值等价。
}

// ── [4] 设置面行源码钉 ──────────────────────────────────────────────────
{
  const labSection = tsCode(read("components/ExperimentalLabSection.tsx"));
  eq([...labSection.matchAll(/testId="lab-toggle-draftRewriteStyle"/g)].length, 1,
    "exactly one lab-toggle-draftRewriteStyle row (621 single-badge contract)");
  eq([...labSection.matchAll(/labLabel\("draftRewriteStyle"/g)].length, 1,
    "the style row badge appears exactly once");
  ok(labSection.includes("s.experimentalDraftRewriteStyle ?? \"\""), "the row reads its own settings key");
  ok(labSection.includes("app.SetExperimentalDraftRewriteStyle(next)"), "the row writes its own setter");
  eq([...labSection.matchAll(/value: "(lauren_tan|peter_steinberger|matt_pocock)"/g)].length, 3,
    "exactly three non-default option values offered");
  const rowIdx = labSection.indexOf('testId="lab-toggle-draftRewriteStyle"');
  const switchIdx = labSection.indexOf('testId="lab-toggle-draftRewrite"');
  const foldIdx = labSection.indexOf('testId="lab-toggle-composerToolsFold"');
  ok(switchIdx > 0 && rowIdx > switchIdx && foldIdx > rowIdx,
    "row order: draftRewrite switch → style radio → composerToolsFold (position hard boundary)");
  const rowBlock = labSection.slice(rowIdx, foldIdx);
  ok(!rowBlock.includes("SetExperimentalDraftRewrite(") && !rowBlock.includes("SetExperimentalDraftRewrite)"),
    "picking a style never touches the draft-rewrite boolean switch (task-book hard boundary)");
}

// ── [5] 双视图 readback ─────────────────────────────────────────────────
{
  const { settingsReadback } = await import("./settings-readback");
  // 出视图即归一化：手写非法值折回空串，单选显示与灯谓词只见合法值。
  const rb = settingsReadback("ExperimentalDraftRewriteStyle", "config.NormalizeDraftRewriteStyle(cfg.Agent.ExperimentalDraftRewriteStyle)");
  ok(rb.startup, "boot snapshot assigns the normalized style exactly once");
  ok(rb.full, "full settings view assigns the normalized style exactly once");
}

// ── [6] 桥接与 mock；改写请求桥签名不变 ─────────────────────────────────
{
  const bridge = tsCode(read("lib/bridge.ts"));
  ok(bridge.includes("SetExperimentalDraftRewriteStyle(style: string): Promise<void>;"),
    "bridge.ts declares SetExperimentalDraftRewriteStyle");
  const mock = tsCode(read("lib/bridgeBrowserMock.ts"));
  ok(mock.includes("async SetExperimentalDraftRewriteStyle(_style: string) {}"),
    "browser mock implements SetExperimentalDraftRewriteStyle");
  const types = tsCode(read("lib/settingsViewTypes.ts"));
  ok(types.includes("experimentalDraftRewriteStyle?: string;"), "SettingsView type carries the style readback");
  // 风格由 Go 侧请求时现读已保存配置：两条改写桥签名保持四参，前端不传风格。
  ok(bridge.includes("RewriteDraftForTab(tabID: string, draft: string, context: string, contextBudgetKB: number): Promise<string>;"),
    "RewriteDraftForTab bridge signature unchanged (no style param — Go reads the saved config)");
  ok(bridge.includes("RewriteDraftForChannel(draft: string, contextTail: string, contextBudgetKB: number): Promise<string>;"),
    "RewriteDraftForChannel bridge signature unchanged");
}

// ── [7] 三语文案 ────────────────────────────────────────────────────────
{
  const keys = [
    "settings.draftRewriteStyle", "settings.draftRewriteStyleHint", "settings.draftRewriteStyle.searchPlaceholder",
    "settings.draftRewriteStyle.default", "settings.draftRewriteStyle.defaultHint",
    "settings.draftRewriteStyle.laurenTan", "settings.draftRewriteStyle.laurenTanHint",
    "settings.draftRewriteStyle.peterSteinberger", "settings.draftRewriteStyle.peterSteinbergerHint",
    "settings.draftRewriteStyle.mattPocock", "settings.draftRewriteStyle.mattPocockHint",
  ];
  const files: Array<["zh" | "en" | "zh-TW", string]> = [["zh", "locales/zh.ts"], ["en", "locales/en.ts"], ["zh-TW", "locales/zh-TW.ts"]];
  for (const [locale, file] of files) {
    const src = read(file);
    let missing = 0;
    for (const key of keys) {
      if (!src.includes(`"${key}"`)) missing += 1;
    }
    eq(missing, 0, `${locale} carries all ${keys.length} tl2596 keys`);
  }
}

// ── [8] DOM 级：真实 SettingsPanel 挂载 ─────────────────────────────────
{
  const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
  Object.assign(globalThis, {
    window: dom.window,
    document: dom.window.document,
    Element: dom.window.Element,
    HTMLElement: dom.window.HTMLElement,
    Node: dom.window.Node,
    Event: dom.window.Event,
    CustomEvent: dom.window.CustomEvent,
    localStorage: dom.window.localStorage,
    sessionStorage: dom.window.sessionStorage,
    IS_REACT_ACT_ENVIRONMENT: true,
  });
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  // @ts-expect-error test harness global
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

  type Fixture = Record<string, unknown>;
  const fixture: Fixture = {
    experimentalDraftRewrite: true,
    experimentalDraftRewriteStyle: "",
    desktopLanguage: "zh",
  };
  const calls = {
    settings: 0,
    styleSet: [] as string[],
    rewriteSwitchSet: [] as boolean[],
  };
  const clone = (v: Fixture): Fixture => JSON.parse(JSON.stringify(v)) as Fixture;
  Object.assign(dom.window, {
    go: {
      main: {
        App: new Proxy({
          Settings: async () => {
            calls.settings += 1;
            return clone(fixture);
          },
          SetExperimentalDraftRewriteStyle: async (style: string) => { calls.styleSet.push(style); fixture.experimentalDraftRewriteStyle = style; },
          SetExperimentalDraftRewrite: async (on: boolean) => { calls.rewriteSwitchSet.push(on); fixture.experimentalDraftRewrite = on; },
          DesktopStartupSettings: async () => clone(fixture),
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
  // 预热 SettingsPanel 内部的 lazy chunk（同一 ESM 缓存，promise 立即就绪）。
  await import("../components/ExperimentalLabSection");
  const { en } = await import("../locales/en");
  const LABEL_DEFAULT = String(en["settings.draftRewriteStyle.default"]);
  const LABEL_LN = String(en["settings.draftRewriteStyle.laurenTan"]);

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
  const settle = async (rounds = 30) => {
    for (let i = 0; i < rounds; i += 1) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
  };
  const flushQueue = async () => { for (let i = 0; i < 40; i += 1) await Promise.resolve(); };

  await renderPanel();
  await settle();

  // 展开全部组并进入视图布局卡。
  const groupToggles = Array.from(document.querySelectorAll<HTMLButtonElement>("button.experimental-lab__group-toggle"));
  ok(groupToggles.length > 0, `lab rail mounted with group headers (got ${groupToggles.length})`);
  for (const btn of groupToggles) await act(async () => { btn.click(); });
  const entryBtn = document.getElementById("lab-entry-viewLayout") as HTMLButtonElement | null;
  ok(entryBtn != null, "viewLayout entry exists in rail");
  if (entryBtn) await act(async () => { entryBtn.click(); });
  await settle(4);

  const styleRow = () => document.querySelector<HTMLElement>('[data-testid="lab-toggle-draftRewriteStyle"]');
  const styleTrigger = () => styleRow()?.querySelector<HTMLButtonElement>("button.settings-select") ?? null;

  ok(styleRow() != null, "the style radio row renders inside the viewLayout card");
  ok(styleTrigger() != null, "the style row renders a SettingsSelect trigger");
  eq(styleTrigger()?.value, "", "readback: the trigger value starts at the default (empty)");
  ok(styleTrigger()?.textContent?.includes(LABEL_DEFAULT) ?? false, "the trigger labels the current choice (默认)");

  // 打开菜单：恰四项，值为 ""/三 id（顺序固定）。
  await act(async () => { styleTrigger()!.click(); await new Promise((r) => setTimeout(r, 5)); });
  const optionValues = Array.from(document.querySelectorAll('[role="option"]')).map((n) => (n as HTMLElement).dataset.value);
  eq(JSON.stringify(optionValues), JSON.stringify(["", "lauren_tan", "peter_steinberger", "matt_pocock"]),
    "the open menu carries exactly the four style options in order");

  // 选土豆姐：走自己的 setter，开关零写入，保存后读回翻新。
  const settingsBefore = calls.settings;
  const lnOption = document.querySelector<HTMLElement>('[role="option"][data-value="lauren_tan"]');
  ok(lnOption != null, `the 土豆姐 option renders (${LABEL_LN})`);
  await act(async () => { lnOption!.click(); await new Promise((r) => setTimeout(r, 5)); });
  await flushQueue();
  await settle(4);
  ok(calls.styleSet.length === 1 && calls.styleSet[0] === "lauren_tan",
    `selecting the style writes exactly once with lauren_tan (got ${JSON.stringify(calls.styleSet)})`);
  eq(calls.rewriteSwitchSet.length, 0, "selecting a style never writes the draft-rewrite boolean switch");
  ok(calls.settings > settingsBefore, "the save triggered a settings reload");
  eq(styleTrigger()?.value, "lauren_tan", "post-save readback: the trigger now shows lauren_tan");
  eq(fixture.experimentalDraftRewriteStyle, "lauren_tan", "fixture (config-on-disk analogue) now lauren_tan");

  // 切回默认：写空串（切回默认不得拼入扩展提示词的设置面半边）。
  await act(async () => { styleTrigger()!.click(); await new Promise((r) => setTimeout(r, 5)); });
  const defOption = document.querySelector<HTMLElement>('[role="option"][data-value=""]');
  ok(defOption != null, "the default option stays selectable");
  await act(async () => { defOption!.click(); await new Promise((r) => setTimeout(r, 5)); });
  await flushQueue();
  await settle(4);
  ok(calls.styleSet.length === 2 && calls.styleSet[1] === "",
    `switching back to default writes the empty value (got ${JSON.stringify(calls.styleSet)})`);
  eq(styleTrigger()?.value, "", "post-save readback: back to the default choice");

  await act(async () => { root.unmount(); });
}

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);

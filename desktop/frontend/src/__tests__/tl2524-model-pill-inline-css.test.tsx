// Run: node scripts/tsx-test.mjs src/__tests__/tl2524-model-pill-inline-css.test.tsx
//
// tl2524 验收——模型服务列表行药丸开关遮挡模型名首字母（tl2494 回归）。
//
// 根因（真浏览器 vite dev 实测复现）：ProviderConnections.css 遗留规则
//   .provider-model-draft--inline input[type="checkbox"] { width:16px; height:16px }
// 特异性 (0,2,1) 压过共享药丸面 .provider-capability-row__switch (0,1,0)——
// 36×20 轨道塌成 16×16；checked 态 ::before 圆点（14px + translateX(16px)）
// 溢出 16px 盒子画到模型名首字母上（「◉pt-6-luna」），未启用行 track 与行底
// 同色不可见。修法=删除该遗留规则（--inline 面内 checkbox 只剩药丸开关一种，
// accent-color 由全局 input[type="checkbox"] 兜底层继续提供）。
//
//   A 破坏即红（CSS 源钉）：回归选择器必须在两份样式源（styles.css 及其
//     @import 的 ProviderConnections.css）中绝迹；同机制扫卫——任何以
//     provider-model 作用域收窄 checkbox 并钉显式宽高的规则一律不得存在
//     （新增同类覆盖即红）；药丸面 36×20 + appearance:none 面钉不动；
//     行标签 grid 列 auto minmax(0,1fr) 不塌缩 + ≥44px 热区（任务书验收5）。
//   B DOM 面（jsdom）：已启用行/未启用行药丸在位（role=switch、类面、稳定
//     可访问名、checked 如实反映启用态）；点药丸/点模型名各恰好一次 toggle
//     （label 契约不破，任务书验收3）；键盘可聚焦。
//
// jsdom 不解析 CSS——尺寸/布局契约按仓内既有口径钉样式源文本（tl2494 套件
// 同款）；真浏览器 36×20 读数另由 vite dev 探针核对（交付回执随附）。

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

// ══════════════════ A. 破坏即红：样式源钉 ══════════════════
{
  const { readFileSync } = await import("node:fs");
  const { join, dirname } = await import("node:path");
  const { fileURLToPath } = await import("node:url");
  const here = dirname(fileURLToPath(import.meta.url));
  const stylesCss = readFileSync(join(here, "..", "styles.css"), "utf8");
  const connectionsCss = readFileSync(join(here, "..", "components", "ProviderConnections.css"), "utf8");
  const catalogCss = readFileSync(join(here, "..", "components", "ProviderCatalogPicker.css"), "utf8");
  // 去注释后扫描，防注释里的选择器字样误报/漏报。
  const strip = (css: string) => css.replace(/\/\*[\s\S]*?\*\//g, "");
  const styles = strip(stylesCss);
  const connections = strip(connectionsCss);
  const catalog = strip(catalogCss);

  // A1 回归选择器绝迹（styles.css 主源 + 两个 @import 组件源；防搬尸）。
  const regressionSelector = /\.provider-model-draft--inline[^\{\n]*input\[type=["']?checkbox["']?\]/;
  ok(!regressionSelector.test(connections), "A1 ProviderConnections.css 回归选择器（--inline input[checkbox]）已删除");
  ok(!regressionSelector.test(styles), "A1 styles.css 主源同样无回归选择器（防搬尸）");
  ok(!regressionSelector.test(catalog), "A1 ProviderCatalogPicker.css 无回归选择器（@import 件全覆盖）");

  // A2 同机制扫卫：任何 provider-model 作用域内钉 checkbox 显式宽高的规则
  // 不得存在（后来者再引入同类覆盖即红；set-gates 等非 provider 作用域不管）。
  const checkboxSizeRule = /provider-model[^\{\}\n]*input\[type=["']?checkbox["']?\][^\{]*\{[^\}]*width\s*:/;
  ok(!checkboxSizeRule.test(connections), "A2 ProviderConnections.css 无 provider-model 作用域 checkbox 尺寸规则（同机制新增即红）");
  ok(!checkboxSizeRule.test(styles), "A2 styles.css 无 provider-model 作用域 checkbox 尺寸规则");
  ok(!checkboxSizeRule.test(catalog), "A2 ProviderCatalogPicker.css 无 provider-model 作用域 checkbox 尺寸规则");

  // A3 药丸面 36×20 + appearance:none（tl2493/tl2494 同面统一外观）。
  const cssRule = (css: string, selector: string): string => {
    const start = css.indexOf(selector);
    if (start < 0) return "";
    const end = css.indexOf("}", start);
    return css.slice(start, end < 0 ? css.length : end);
  };
  const face = cssRule(styles, ".provider-capability-row__switch {");
  ok(face.includes("width: 36px") && face.includes("height: 20px"), "A3 药丸轨道面显式 36×20（tl2494 行内药丸塌缩即红）");
  ok(face.includes("appearance: none"), "A3 药丸原生外观接管（appearance:none）");

  // A4 行标签 grid 列不塌缩 + ≥44px 热区（任务书验收5：grid 列不塌缩断言）。
  const modelLabel = cssRule(styles, ".provider-model-draft__model,");
  const modelLabelOwn = cssRule(styles, ".provider-model-draft__model {");
  ok(modelLabel.includes("grid-template-columns: auto minmax(0, 1fr)"), "A4 行标签共享规则 grid 列 = auto minmax(0,1fr)（轨道列不塌缩）");
  ok(modelLabelOwn.includes("min-height: 44px"), "A4 行标签 ≥44px 热区（tl2494 锚不动）");

  // A5 全局兜底层 accent-color 在位（删除行内规则后勾选色仍有来源）。
  ok(
    cssRule(styles, 'input[type="checkbox"] {').includes("accent-color"),
    "A5 全局 checkbox accent-color 兜底层在位（删除 16px 规则后勾选色不断供）",
  );
}

// ══════════════════ B. DOM 面：行药丸契约 ══════════════════
{
  const { JSDOM } = await import("jsdom");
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
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: false, media: "", onchange: null,
      addEventListener() {}, removeEventListener() {}, addListener() {}, dispatchEvent: () => false,
    }),
  });

  const { act } = await import("react");
  const { createRoot } = await import("react-dom/client");
  const { LocaleProvider } = await import("../lib/i18n");
  const { ProviderEditorModelPicker } = await import("../components/SettingsPanel");

  const root = createRoot(document.getElementById("root")!);
  const candidates = ["gpt-6-luna", "gpt-6.2-sol", "gpt-6.3-astra", "gpt-6-nano"];
  // 已启用 3 行 + 未启用 1 行（对齐报障现场：3 行启用、其余未启用）。
  const enabled = ["gpt-6-luna", "gpt-6.2-sol", "gpt-6.3-astra"];
  let toggles = 0;
  const wait = (ms = 0) => new Promise((r) => setTimeout(r, ms));
  const settle = async (rounds = 8) => {
    for (let i = 0; i < rounds; i += 1) await act(async () => { await wait(); });
  };
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ProviderEditorModelPicker
          providerName="prov"
          candidates={candidates}
          selectedModels={enabled}
          visionModels={[]}
          visionModelsConfigured={false}
          modelCapabilities={[]}
          contextWindows={{}}
          disabled={false}
          onToggleModel={() => { toggles += 1; }}
          onSelectAll={() => undefined}
          onClear={() => undefined}
          onInvert={() => undefined}
        />
      </LocaleProvider>,
    );
  });
  await settle();

  const rows = Array.from(document.querySelectorAll<HTMLElement>(".provider-model-draft__option"));
  eq(rows.length, 4, "B 四行模型全部渲染（3 启用 + 1 未启用）");

  // 每行药丸在位：类面/role/稳定可访问名/checked 如实反映启用态（已启用行
  // 与未启用行都要有可见开关——报障未启用行 track 不可见即此断言的样式源
  // 已在 A3 钉死，DOM 侧钉存在性与状态真实性）。
  let allPillsOk = true;
  let checkedMatchesEnabled = true;
  for (const row of rows) {
    const pill = row.querySelector<HTMLInputElement>("label.provider-model-draft__model input[role='switch']");
    if (!pill || pill.className !== "provider-capability-row__switch" || pill.type !== "checkbox") allPillsOk = false;
    const modelName = row.querySelector("label.provider-model-draft__model span")?.textContent ?? "";
    if (pill!.checked !== enabled.includes(modelName)) checkedMatchesEnabled = false;
  }
  ok(allPillsOk, "B 每行药丸：共享轨道类面 + 原生 checkbox + role=switch 在位（未启用行同样有开关）");
  ok(checkedMatchesEnabled, "B checked 状态如实反映启用集合（3 开 1 关不串行）");
  const firstPill = rows[0].querySelector<HTMLInputElement>("input[role='switch']")!;
  eq(firstPill.getAttribute("aria-label"), "Enable gpt-6-luna", "B 稳定可访问名（模型 ID，tl2494 锚）");

  // label 契约：点药丸一次、点模型名文字一次，各恰好一次 toggle（验收3）。
  await act(async () => { firstPill.click(); });
  eq(toggles, 1, "B 点药丸恰好一次 toggle");
  await act(async () => { (rows[1].querySelector("label.provider-model-draft__model span") as HTMLSpanElement).click(); });
  eq(toggles, 2, "B 点模型名文字恰好一次 toggle（label 契约不破）");
  firstPill.focus();
  eq(document.activeElement, firstPill, "B 药丸可键盘聚焦（Space 原生切换路径在）");

  await act(async () => { root.unmount(); });
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
console.log("PASS tl2524: model list pill switch keeps the shared 36x20 face (inline 16px legacy rule removed)");

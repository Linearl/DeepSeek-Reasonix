// Run: node scripts/tsx-test.mjs src/__tests__/completion-report-path-links.test.tsx
//
// tl1905: CompletionReportCard must render field values through the same
// Markdown local-path linkification pipeline as assistant message prose so
// workspace-relative and absolute paths in deliverables / changes / verification
// / remaining fields render as clickable .md-rich-link--local chips instead of
// inert plain text or inert backtick text.

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", {
  url: "https://reasonix.local/",
});
const { window } = dom;

// Install DOM globals before dynamically importing React DOM and components.
(globalThis as Record<string, unknown>).window = window;
(globalThis as Record<string, unknown>).document = window.document;
(globalThis as Record<string, unknown>).HTMLElement = window.HTMLElement;
(globalThis as Record<string, unknown>).MouseEvent = window.MouseEvent;
(globalThis as Record<string, unknown>).Node = window.Node;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: window.navigator });
(globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;

const opened: string[] = [];
const browsed: string[] = [];
const probeMap: Record<string, string> = {};

(window as unknown as Record<string, unknown>).go = {
  main: {
    App: {
      OpenLocalPath: async (path: string) => {
        opened.push(path);
      },
      ExternalOpeners: async () => ({
        openers: [{ id: "vscode", name: "VS Code", kind: "editor" as const }],
        preferred: "vscode",
      }),
      OpenLocalPathInExternalOpener: async () => {},
      RevealPath: async () => {},
      ResolveOpenablePathForTab: async (_tabID: string, path: string) => probeMap[path] ?? "",
    },
  },
};
(window as unknown as Record<string, unknown>).runtime = {
  BrowserOpenURL: (url: string) => {
    browsed.push(url);
  },
};

let passed = 0;
let failed = 0;

function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    ok(true, label);
  } else {
    ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
  }
}

const { createElement, useEffect } = await import("react");
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { parseCompletionReport } = await import("../lib/completionReport");
const { preloadMarkdownHistory } = await import("../components/Markdown");
const { CompletionReportCard } = await import("../components/CompletionReportCard");
const { MarkdownImageTabContext } = await import("../components/MarkdownImageContext");
const { ToastProvider } = await import("../lib/toast");
const { LocaleProvider, preloadLocale, useI18n } = await import("../lib/i18n");
import type { CompletionReportFields } from "../lib/completionReport";
import type { Locale } from "../lib/i18n";

await preloadMarkdownHistory();
await preloadLocale("zh");
await preloadLocale("zh-TW");
await preloadLocale("en");

function LocaleDriver({ locale }: { locale: Locale }) {
  const { setPref } = useI18n();
  useEffect(() => {
    setPref(locale);
  }, [locale, setPref]);
  return null;
}

async function flushAsync() {
  for (let i = 0; i < 6; i += 1) {
    await act(async () => {
      await new Promise<void>((resolveTimer) => setTimeout(resolveTimer, 5));
    });
  }
}

async function renderCard(
  fields: CompletionReportFields,
  opts: { tabId?: string; locale?: Locale; id?: string } = {},
): Promise<{ container: HTMLElement; unmount: () => Promise<void> }> {
  window.document.body.innerHTML = "";
  const container = window.document.createElement("div");
  window.document.body.appendChild(container);
  const root = createRoot(container);
  const locale = opts.locale ?? "zh";

  const cardEl = createElement(CompletionReportCard, { fields, id: opts.id ?? "msg-1-report" });
  const tabbed = opts.tabId !== undefined
    ? createElement(MarkdownImageTabContext.Provider, { value: opts.tabId }, cardEl)
    : cardEl;
  const tree = createElement(
    LocaleProvider,
    null,
    createElement(LocaleDriver, { locale }),
    createElement(ToastProvider, null, tabbed),
  );

  await act(async () => {
    root.render(tree);
  });
  await flushAsync();
  return {
    container,
    unmount: async () => {
      await act(async () => {
        root.unmount();
      });
    },
  };
}

function rowDd(container: HTMLElement, index: number): HTMLElement {
  const dds = container.querySelectorAll<HTMLElement>(".completion-report__row dd");
  const target = dds[index];
  if (!target) throw new Error(`missing completion-report dd at index ${index}`);
  return target;
}

console.log("\ntl1905 — completion report card path links (parsed end-to-end)");

{
  opened.length = 0;
  browsed.length = 0;
  const relBacktick = "docs/reasonix/handoff/转线交接-fork开发新15→新16-20261201.md";
  const relPlain = "docs/reasonix/handoff/包132出包台账-20261201.md";
  const relChanges = "desktop/frontend/src/components/CompletionReportCard.tsx";
  const absChanges = "C:\\Users\\yinji\\demo\\report.md";
  const absVerify = "D:\\Project\\verify\\check-log.txt";
  const fileUrlRemaining = "file:///D:/logs/risk.md";

  probeMap[relBacktick] = `C:\\ws\\${relBacktick.replace(/\//g, "\\")}`;
  probeMap[relPlain] = `C:\\ws\\${relPlain.replace(/\//g, "\\")}`;
  probeMap[relChanges] = `C:\\ws\\${relChanges.replace(/\//g, "\\")}`;

  const rawReply = [
    "已完成全部核验。",
    "",
    `- 交付物: \`${relBacktick}\`、${relPlain}`,
    `- 变更: 调整 \`${relChanges}\` 与 ${absChanges}`,
    `- 验证: 日志见 \`${absVerify}\`，命令 \`npx tsc --noEmit\` 通过；\`pnpm build\` 全绿`,
    `- 未做 / 风险: 跟踪 ${fileUrlRemaining}`,
  ].join("\n");

  const parsed = parseCompletionReport(rawReply);
  ok(parsed !== null, "parseCompletionReport parses report with backtick and plain paths");

  const { container, unmount } = await renderCard(parsed!.fields, { tabId: "tab-1905", locale: "zh" });

  // Deliverables row: both backtick and plain relative paths become clickable local chips.
  const delivDd = rowDd(container, 0);
  const delivLinks = Array.from(delivDd.querySelectorAll<HTMLAnchorElement>("a.md-rich-link--local"));
  eq(delivLinks.length, 2, "deliverables row renders 2 clickable local-path chips");
  eq(delivLinks[0].textContent?.trim(), relBacktick, "backtick CJK+arrow relative path preserves label");
  ok(delivLinks[0].querySelector("svg") !== null, "deliverables backtick path chip renders file icon");
  eq(delivDd.querySelectorAll("code").length, 0, "linkified backtick path no longer renders as inert <code>");
  eq(delivLinks[1].textContent?.trim(), relPlain, "plain relative path preserves label");

  await act(async () => {
    delivLinks[0].dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
  });
  eq(opened.length, 1, "clicking deliverables relative path chip invokes OpenLocalPath once");
  eq(
    opened[0],
    `C:/ws/${relBacktick}`,
    "OpenLocalPath receives resolved absolute path for deliverables chip",
  );
  eq(browsed.length, 0, "system browser is not called for local path chip");

  // Changes row: relative path + Windows drive path both linkify.
  const changesDd = rowDd(container, 1);
  const changesLinks = Array.from(changesDd.querySelectorAll<HTMLAnchorElement>("a.md-rich-link--local"));
  eq(changesLinks.length, 2, "changes row renders clickable chips for relative and drive paths");
  await act(async () => {
    changesLinks[1].dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
  });
  eq(opened[1], "C:/Users/yinji/demo/report.md", "clicking changes drive path opens decoded path");

  // Verification row: backtick absolute path linkifies while non-path backtick commands stay <code>.
  const verifyDd = rowDd(container, 2);
  const verifyLinks = Array.from(verifyDd.querySelectorAll<HTMLAnchorElement>("a.md-rich-link--local"));
  const verifyCodes = Array.from(verifyDd.querySelectorAll<HTMLElement>("code.md-code"));
  eq(verifyLinks.length, 1, "verification row linkifies only the real path span");
  eq(verifyLinks[0].textContent?.trim(), absVerify, "verification absolute path chip label matches");
  eq(verifyCodes.length, 2, "non-path backtick commands stay inert <code class='md-code'>");
  eq(verifyCodes[0].textContent, "npx tsc --noEmit", "first command stays code, not link");
  eq(verifyCodes[1].textContent, "pnpm build", "second command stays code, not link");

  await act(async () => {
    verifyLinks[0].dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
  });
  eq(opened[2], "D:/Project/verify/check-log.txt", "clicking verification path opens decoded path");

  // Remaining row: file:/// URL linkifies and opens locally.
  const remDd = rowDd(container, 3);
  const remLinks = Array.from(remDd.querySelectorAll<HTMLAnchorElement>("a.md-rich-link--local"));
  eq(remLinks.length, 1, "remaining row linkifies file:/// URL");
  await act(async () => {
    remLinks[0].dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
  });
  eq(opened[3], "D:/logs/risk.md", "clicking remaining file:/// chip opens decoded path");
  eq(browsed.length, 0, "no local chip ever falls through to BrowserOpenURL");

  await unmount();
}

console.log("\ntl1905 — false-positive guards (plain text, non-path code, missing files, empty)");

{
  const missingRel = "docs/does-not-exist/ghost.md";
  delete probeMap[missingRel];
  const fields: CompletionReportFields = {
    deliverables: `无路径纯文本；\`feat-tl1905\`；\`git diff docs/a.md\`；不存在的 \`${missingRel}\``,
    changes: "活跃标签页镜像到 localStorage，版本 1.2.3，比例 3/4，日期 2026/12/01",
    verification: "",
    remaining: "",
  };
  const { container, unmount } = await renderCard(fields, { tabId: "tab-guard", locale: "zh" });

  const delivDd = rowDd(container, 0);
  eq(delivDd.querySelectorAll("a").length, 0, "non-path backticks and missing relative path produce zero anchors");
  const delivCodes = Array.from(delivDd.querySelectorAll("code.md-code")).map((el) => el.textContent);
  ok(delivCodes.includes("feat-tl1905"), "branch name backtick stays code");
  ok(delivCodes.includes("git diff docs/a.md"), "mixed-content backtick stays code");
  ok(delivDd.textContent?.includes(missingRel) === true, "missing relative path degrades to visible plain text");

  const changesDd = rowDd(container, 1);
  eq(changesDd.querySelectorAll("a").length, 0, "plain prose / version / fraction / date produce zero anchors");

  const verifyRow = container.querySelectorAll(".completion-report__row")[2];
  ok(verifyRow?.classList.contains("completion-report__row--empty"), "empty field keeps --empty class");
  eq(rowDd(container, 2).textContent, "无", "empty field renders localized none text");
  eq(rowDd(container, 2).querySelectorAll("a").length, 0, "empty field produces zero anchors");

  await unmount();
}

console.log("\ntl1905 — trilingual consistency (zh / zh-TW / en)");

{
  const relPath = "docs/reasonix/handoff/trilingual-check.md";
  probeMap[relPath] = "C:\\ws\\docs\\reasonix\\handoff\\trilingual-check.md";
  const fields: CompletionReportFields = {
    deliverables: `\`${relPath}\``,
    changes: "D:\\work\\change.ts",
    verification: "`pnpm build`",
    remaining: "",
  };
  const cases: Array<{ locale: Locale; title: string; delivLabel: string; noneText: string }> = [
    { locale: "zh", title: "完成汇报", delivLabel: "交付物", noneText: "无" },
    { locale: "zh-TW", title: "完成匯報", delivLabel: "交付物", noneText: "無" },
    { locale: "en", title: "Completion report", delivLabel: "Deliverables", noneText: "None" },
  ];

  for (const c of cases) {
    const { container, unmount } = await renderCard(fields, { tabId: "tab-i18n", locale: c.locale });
    eq(
      // tl2436: 卡片折叠化后标题行类名 __head → __summary（details/summary）。
      container.querySelector(".completion-report__summary span")?.textContent,
      c.title,
      `${c.locale}: card title localized`,
    );
    eq(
      container.querySelector(".completion-report__row dt")?.textContent,
      c.delivLabel,
      `${c.locale}: deliverables label localized`,
    );
    eq(
      rowDd(container, 0).querySelectorAll("a.md-rich-link--local").length,
      1,
      `${c.locale}: deliverables relative path renders clickable chip`,
    );
    eq(
      rowDd(container, 1).querySelectorAll("a.md-rich-link--local").length,
      1,
      `${c.locale}: changes absolute path renders clickable chip`,
    );
    eq(
      rowDd(container, 2).querySelectorAll("a").length,
      0,
      `${c.locale}: non-path backtick command stays inert`,
    );
    eq(
      rowDd(container, 3).textContent,
      c.noneText,
      `${c.locale}: empty field renders localized none text`,
    );
    await unmount();
  }
}

console.log("\ntl1905 — dual red-on-break guards (no tab context + CSS contract)");

{
  opened.length = 0;
  const relPath = "docs/reasonix/handoff/no-tab-check.md";
  probeMap[relPath] = "C:\\ws\\docs\\reasonix\\handoff\\no-tab-check.md";
  const fields: CompletionReportFields = {
    deliverables: `\`${relPath}\``,
    changes: "C:\\abs\\still-works.md",
    verification: "",
    remaining: "",
  };
  // Without MarkdownImageTabContext, relative path must degrade to plain text
  // (never leave an unresolvable dead chip), while absolute path still works.
  const { container, unmount } = await renderCard(fields, { tabId: undefined, locale: "en" });
  eq(
    rowDd(container, 0).querySelectorAll("a").length,
    0,
    "dual guard: relative path without tab context degrades to plain text (no dead chip)",
  );
  ok(
    rowDd(container, 0).textContent?.includes(relPath) === true,
    "dual guard: degraded relative path preserves readable text",
  );
  const absLink = rowDd(container, 1).querySelector<HTMLAnchorElement>("a.md-rich-link--local");
  ok(absLink !== null, "dual guard: absolute path still renders clickable chip without tab context");
  await act(async () => {
    absLink?.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
  });
  eq(opened[0], "C:/abs/still-works.md", "dual guard: absolute path still opens without tab context");
  await unmount();

  const here = dirname(fileURLToPath(import.meta.url));
  const stylesCss = readFileSync(resolve(here, "../styles.css"), "utf8");
  ok(
    /\.completion-report__row\s+dd\s*>\s*\.md\s*\{[^}]*white-space:\s*normal/s.test(stylesCss),
    "CSS contract: completion report markdown resets pre-wrap to normal",
  );
  ok(
    /\.completion-report__row\s+dd\s*>\s*\.md\s*>\s*:last-child\s*\{[^}]*margin-bottom:\s*0/s.test(stylesCss),
    "CSS contract: completion report markdown last child has zero bottom margin",
  );
}

console.log(`\n${passed} passed, ${failed} failed`);
dom.window.close();
process.exit(failed === 0 ? 0 : 1);

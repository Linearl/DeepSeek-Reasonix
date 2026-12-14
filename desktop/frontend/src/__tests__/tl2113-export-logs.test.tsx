// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2113-export-logs.test.tsx
//
// tl2113 验收测试（导出日志改为后台打包 zip + 完成后经 RevealPath 打开文件管理器）：
//  ① 双入口（帮助菜单 help-export-logs 与调色板 cmd-export-logs）点击后不再触发
//     任何设置页导航（无 setSettingsTarget / setSettingsFocus 副作用），均走
//     exportLogsAction 后台导出；
//  ② 打包期间立刻弹非阻塞「正在导出日志中」toast，UI 不挂起，重复点击防并发重入；
//  ③ 打包完成后弹包含导出路径的完成 toast，且仅在完成回调之后才调用 RevealPath；
//  ④ 失败路径（reject 或空路径）出错误 toast，且绝对不调用 RevealPath；
//  ⑤ HelpMenuButton 选中导出日志后立即关闭菜单弹层（不再滞留屏幕）；
//  ⑥ 三语（zh/zh-TW/en）文案齐全 + bridge 声明与 mock 齐备 + 非目标项不动。

import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";

import { HelpMenuButton } from "../components/HelpMenuButton";
import { createExportLogsRunner } from "../lib/exportLogs";
import { LocaleProvider, type DictKey } from "../lib/i18n";
import type { ToastOptions } from "../lib/toast";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

const here = dirname(fileURLToPath(import.meta.url));
const appTsx = readFileSync(join(here, "..", "App.tsx"), "utf8");
const bridgeTs = readFileSync(join(here, "..", "lib", "bridge.ts"), "utf8");

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

function eq<T>(actual: T, expected: T, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

function translateZh(key: DictKey, vars?: Record<string, string | number>): string {
  const raw = zh[key] ?? en[key] ?? key;
  if (!vars) return raw;
  return raw.replace(/\{(\w+)\}/g, (_m, name: string) => String(vars[name] ?? ""));
}

function formatErrZh(actionKey: DictKey, err: unknown): string {
  const action = translateZh(actionKey);
  const raw = err instanceof Error ? err.message : String(err ?? "");
  return raw ? `${action}失败：${raw}` : `${action}失败`;
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

type ToastRecord = {
  text: string;
  level: "info" | "warn" | "error";
  options?: ToastOptions;
};

async function runTests() {
  console.log("\ntl2113 export logs background zip + RevealPath");

  // ── ① 破坏即红对偶(a)：App.tsx 双入口零导航副作用 + 触发 exportLogsAction ──
  {
    const paletteBlockMatch = appTsx.match(/id: "cmd-export-logs"[\s\S]*?(?=id: "cmd-open-log-dir")/);
    ok(Boolean(paletteBlockMatch), "App.tsx contains palette cmd-export-logs block");
    const paletteBlock = paletteBlockMatch?.[0] ?? "";
    ok(paletteBlock.includes("exportLogsAction()"), "palette cmd-export-logs triggers exportLogsAction()");
    ok(!paletteBlock.includes("setSettingsTarget"), "palette cmd-export-logs has ZERO setSettingsTarget navigation");
    ok(!paletteBlock.includes("setSettingsFocus"), "palette cmd-export-logs has ZERO setSettingsFocus navigation");
    ok(!paletteBlock.includes("model-stats") && !paletteBlock.includes("diagnostics"), "palette cmd-export-logs no longer references model-stats or diagnostics");

    const helpBlockMatch = appTsx.match(/key: "help-export-logs"[\s\S]*?(?=key: "help-about")/);
    ok(Boolean(helpBlockMatch), "App.tsx contains help-export-logs block");
    const helpBlock = helpBlockMatch?.[0] ?? "";
    ok(helpBlock.includes("exportLogsAction()"), "help-export-logs triggers exportLogsAction()");
    ok(!helpBlock.includes("setSettingsTarget"), "help-export-logs has ZERO setSettingsTarget navigation");
    ok(!helpBlock.includes("setSettingsFocus"), "help-export-logs has ZERO setSettingsFocus navigation");
    ok(!helpBlock.includes("model-stats") && !helpBlock.includes("diagnostics"), "help-export-logs no longer references model-stats or diagnostics");

    const actionMatch = appTsx.match(/const exportLogsAction = useCallback\([\s\S]*?\}, \[showToast, t\]\);/);
    ok(Boolean(actionMatch), "App.tsx defines shared exportLogsAction callback");
    const actionBlock = actionMatch?.[0] ?? "";
    ok(actionBlock.includes("app.ExportLogs()"), "exportLogsAction invokes app.ExportLogs()");
    ok(actionBlock.includes("app.RevealPath(path)"), "exportLogsAction routes file manager open through app.RevealPath");
    ok(!actionBlock.includes("setSettingsTarget") && !actionBlock.includes("setSettingsFocus"), "exportLogsAction performs zero settings navigation");

    // Non-goal check: cmd-open-log-dir remains untouched.
    ok(appTsx.includes('id: "cmd-open-log-dir"') && appTsx.includes("app.RevealPath(topicbarLogDirectory)"), "non-goal: cmd-open-log-dir stays untouched");
  }

  // ── ② 打包期间非阻塞 toast + 防重入 + ③ 完成后 RevealPath 定位（严格顺序）──
  {
    const order: string[] = [];
    const toasts: ToastRecord[] = [];
    const revealed: string[] = [];
    let exportCalls = 0;
    const gate = deferred<string>();

    const runner = createExportLogsRunner({
      exportLogs: () => {
        exportCalls += 1;
        order.push("export:start");
        return gate.promise;
      },
      revealPath: async (path: string) => {
        order.push("reveal");
        revealed.push(path);
      },
      showToast: (text, level = "info", options) => {
        order.push(`toast:${level}:${text}`);
        toasts.push({ text, level, options });
      },
      t: translateZh,
      formatError: formatErrZh,
    });

    const firstRun = runner.run();
    eq(exportCalls, 1, "first click starts ExportLogs once");
    eq(runner.isRunning(), true, "runner reports in-flight while background packaging runs");
    eq(toasts.length, 1, "immediately shows non-blocking in-progress toast");
    eq(toasts[0]?.level, "info", "in-progress toast uses info level");
    eq(toasts[0]?.text, zh["exportLogs.inProgress"], "in-progress toast displays localized copying copy");
    // 破坏即红对偶(b)：打包尚未完成时，RevealPath 不得被提前调用。
    eq(revealed.length, 0, "RevealPath is NOT called while packaging is still pending");

    // Re-entrancy guard while export is in flight.
    const dupResult = await runner.run();
    eq(dupResult, null, "duplicate click during active export returns null");
    eq(exportCalls, 1, "duplicate click does not launch a second concurrent zip");
    eq(revealed.length, 0, "RevealPath still not called during duplicate click");

    const zipPath = "C:\\Users\\test\\AppData\\Roaming\\reasonix\\export-log\\reasonix-logs-20261208-223000-a1b2c3\\reasonix-logs-20261208-223000.zip";
    gate.resolve(zipPath);
    const resolvedPath = await firstRun;

    eq(resolvedPath, zipPath, "runner resolves with exported zip path");
    eq(runner.isRunning(), false, "runner resets in-flight after completion");
    eq(revealed.length, 1, "RevealPath is called once after export finishes");
    eq(revealed[0], zipPath, "RevealPath receives the exact exported zip path");

    const doneToast = toasts[toasts.length - 1];
    eq(doneToast?.level, "info", "completion toast uses info level");
    ok(Boolean(doneToast?.text.includes(zipPath)), "completion toast explicitly displays the exported zip path");

    const exportStartIdx = order.indexOf("export:start");
    const doneToastIdx = order.findIndex((entry) => entry.startsWith("toast:info:") && entry.includes(zipPath));
    const revealIdx = order.indexOf("reveal");
    ok(exportStartIdx >= 0 && doneToastIdx > exportStartIdx && revealIdx > doneToastIdx,
      "ordering contract: export starts -> completion toast -> RevealPath");
  }

  // ── ④ 破坏即红对偶(b)：失败路径（reject 与空路径）不得调用 RevealPath ──
  {
    const toasts: ToastRecord[] = [];
    const revealed: string[] = [];
    const runner = createExportLogsRunner({
      exportLogs: async () => {
        throw new Error("disk full");
      },
      revealPath: async (path: string) => {
        revealed.push(path);
      },
      showToast: (text, level = "info", options) => {
        toasts.push({ text, level, options });
      },
      t: translateZh,
      formatError: formatErrZh,
    });

    const result = await runner.run();
    eq(result, null, "rejected export resolves runner to null");
    eq(runner.isRunning(), false, "runner resets in-flight after failure");
    eq(revealed.length, 0, "failure path (reject) MUST NOT call RevealPath");
    const errToast = toasts[toasts.length - 1];
    eq(errToast?.level, "error", "failure emits error toast");
    ok(Boolean(errToast?.text.includes("disk full")), "error toast surfaces backend failure reason");
  }

  {
    const toasts: ToastRecord[] = [];
    const revealed: string[] = [];
    const runner = createExportLogsRunner({
      exportLogs: async () => "   ",
      revealPath: async (path: string) => {
        revealed.push(path);
      },
      showToast: (text, level = "info", options) => {
        toasts.push({ text, level, options });
      },
      t: translateZh,
      formatError: formatErrZh,
    });

    const result = await runner.run();
    eq(result, null, "empty export path is treated as failure");
    eq(revealed.length, 0, "empty export path MUST NOT call RevealPath");
    eq(toasts[toasts.length - 1]?.level, "error", "empty export path emits error toast");
  }

  // RevealPath rejection after zip creation still shows done toast + error toast without crashing.
  {
    const toasts: ToastRecord[] = [];
    const runner = createExportLogsRunner({
      exportLogs: async () => "/tmp/reasonix-logs-20261208-223100.zip",
      revealPath: async () => {
        throw new Error("explorer launch failed");
      },
      showToast: (text, level = "info", options) => {
        toasts.push({ text, level, options });
      },
      t: translateZh,
      formatError: formatErrZh,
    });

    const result = await runner.run();
    eq(result, "/tmp/reasonix-logs-20261208-223100.zip", "export zip path still returned if RevealPath fails");
    ok(toasts.some((item) => item.level === "info" && item.text.includes("reasonix-logs-20261208-223100.zip")),
      "completion toast with path still shown before reveal error");
    ok(toasts.some((item) => item.level === "error" && item.text.includes("explorer launch failed")),
      "RevealPath failure surfaces error toast");
  }

  // ── ⑤ HelpMenuButton 交互实测：点击导出日志关闭弹层、零导航、触发导出 ──
  {
    const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", {
      url: "http://localhost/",
    });
    const prevWindow = globalThis.window;
    const prevDocument = globalThis.document;
    const prevNode = globalThis.Node;
    const prevHTMLElement = globalThis.HTMLElement;
    const prevRAF = globalThis.requestAnimationFrame;
    const prevCAF = globalThis.cancelAnimationFrame;

    const prevActEnv = (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT;

    Object.assign(globalThis, {
      IS_REACT_ACT_ENVIRONMENT: true,
      window: dom.window,
      document: dom.window.document,
      Node: dom.window.Node,
      HTMLElement: dom.window.HTMLElement,
      requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(Date.now()), 0) as unknown as number,
      cancelAnimationFrame: (id: number) => clearTimeout(id),
    });

    const container = dom.window.document.getElementById("root") as HTMLDivElement;
    const root = createRoot(container);
    let navCalls = 0;
    let exportClicks = 0;

    try {
      await act(async () => {
        root.render(
          <LocaleProvider>
            <HelpMenuButton
              items={[
                {
                  key: "help-export-logs",
                  label: zh["palette.cmd.exportLogs"],
                  onSelect: () => {
                    exportClicks += 1;
                  },
                },
                {
                  key: "help-about",
                  label: zh["palette.cmd.about"],
                  onSelect: () => {
                    navCalls += 1;
                  },
                },
              ]}
            />
          </LocaleProvider>,
        );
      });

      const trigger = container.querySelector<HTMLButtonElement>("button.help-menu-button");
      ok(Boolean(trigger), "HelpMenuButton renders trigger button");

      await act(async () => {
        trigger?.click();
      });
      const menuBefore = dom.window.document.querySelector('[role="menu"]');
      ok(Boolean(menuBefore), "clicking ? opens the help menu popup");

      const exportBtn = Array.from(dom.window.document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]'))
        .find((el) => el.textContent?.includes(zh["palette.cmd.exportLogs"]));
      ok(Boolean(exportBtn), "help menu renders export-logs item");

      await act(async () => {
        exportBtn?.click();
      });

      eq(exportClicks, 1, "clicking help-export-logs triggers export callback");
      eq(navCalls, 0, "clicking help-export-logs causes zero navigation callbacks");
      eq(dom.window.document.querySelector('[role="menu"]'), null, "help menu closes immediately after selecting export-logs");
    } finally {
      await act(async () => {
        root.unmount();
      });
      dom.window.close();
      Object.assign(globalThis, {
        IS_REACT_ACT_ENVIRONMENT: prevActEnv,
        window: prevWindow,
        document: prevDocument,
        Node: prevNode,
        HTMLElement: prevHTMLElement,
        requestAnimationFrame: prevRAF,
        cancelAnimationFrame: prevCAF,
      });
    }
  }

  // ── ⑥ 三语键集与 bridge 声明核对 ──
  {
    const locales: Array<[string, Record<string, string>]> = [["en", en], ["zh", zh], ["zh-TW", zhTW]];
    for (const [name, dict] of locales) {
      ok(Boolean(dict["exportLogs.inProgress"]?.trim()), `${name}.exportLogs.inProgress is present and non-empty`);
      ok(Boolean(dict["exportLogs.done"]?.includes("{path}")), `${name}.exportLogs.done includes {path} placeholder`);
      ok(Boolean(dict["palette.cmd.exportLogs"]?.trim()), `${name}.palette.cmd.exportLogs is present`);
    }
    ok(bridgeTs.includes("ExportLogs(): Promise<string>;"), "bridge.ts AppBindings declares ExportLogs(): Promise<string>");
    // tl2116 mock 拆分：mock 实现断言改读 bridgeBrowserMock.ts（rot154 批4）。
    ok(readFileSync(new URL("../lib/bridgeBrowserMock.ts", import.meta.url), "utf8").includes("async ExportLogs()"), "bridge.ts mockApp implements ExportLogs()");
  }

  console.log(`\n${passed} passed, ${failed} failed`);
  if (failed > 0) process.exit(1);
}

void runTests();

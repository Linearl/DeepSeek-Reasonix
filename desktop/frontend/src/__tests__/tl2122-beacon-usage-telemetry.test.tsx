// Run: node scripts/tsx-test.mjs src/__tests__/tl2122-beacon-usage-telemetry.test.tsx
//
// tl2122 验收测试（beacon 遥测补采三信号·前端埋点面）：
//  ① 闭集 id 词表与隐私守卫：panel_open/dock_tab 仅放行闭集 id+时间戳，拒绝
//     任何路径/自由文本/未知 id；
//  ② store 订阅全链路：useLayoutStore（workspace/terminal/8 项 dock_tab）、
//     useAppNavigationStore（settings 全 pane 含 settings_experimental / trash /
//     heartbeat）、useHistoryViewStore（history）、useOverlayStore
//     （command_palette/shortcuts）；
//  ③ DOM MutationObserver 覆盖层面板（tasklist/collab_inbox/collab_hub/
//     resource/workflow/session_wall/feedback）：仅闭合→打开态跃迁触发一次，
//     保持挂载不重复上报；
//  ④ 防重复上报（破坏即红）：同面板 500ms 窗内去重、同 dock_tab 连续无变化/
//     200ms 抖动去重、重复调用 installBeaconUsageTelemetry 幂等不双报；
//  ⑤ 缺失 binding / promise reject 零冒泡 + main.tsx 动态 import 零首屏包体增量。

import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  url: "https://localhost/",
});
const win = dom.window as unknown as Record<string, unknown>;
if (typeof globalThis.window === "undefined") {
  (globalThis as unknown as Record<string, unknown>).window = win;
  (globalThis as unknown as Record<string, unknown>).document = win.document;
  (globalThis as unknown as Record<string, unknown>).Element = win.Element;
  (globalThis as unknown as Record<string, unknown>).Node = win.Node;
  (globalThis as unknown as Record<string, unknown>).MutationObserver = win.MutationObserver;
}
const g = globalThis as unknown as { window: { go?: unknown } };

const here = dirname(fileURLToPath(import.meta.url));
const mainTsx = readFileSync(join(here, "..", "main.tsx"), "utf8");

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

type RecordCalls = Array<{ signal: string; bucket: string; ts: number }>;

async function main() {
  const tap = await import("../lib/beaconUsageTelemetry");
  const { installBeaconUsageTelemetry } = await import("../lib/beaconUsageTelemetryInstall");
  const { useLayoutStore } = await import("../store/layout");
  const { useAppNavigationStore } = await import("../store/appNavigation");
  const { useHistoryViewStore } = await import("../store/historyView");
  const { useOverlayStore } = await import("../store/overlays");

  let fakeNow = 1_796_750_000_000;
  const nowFn = () => fakeNow;

  function withBindings(): { calls: RecordCalls } {
    const calls: RecordCalls = [];
    g.window.go = {
      main: {
        App: {
          RecordBeaconUsage: (signal: string, bucket: string, ts: number) => {
            calls.push({ signal, bucket, ts });
            return Promise.resolve();
          },
        },
      },
    };
    tap.__resetBeaconUsageForTest(nowFn);
    return { calls };
  }

  process.stdout.write("tl2122 beacon usage telemetry — frontend tap & observers\n");

  // ① 闭集 id + 时间戳 + 隐私拒收
  {
    const { calls } = withBindings();
    ok(tap.notePanelOpen("tasklist"), "panel_open(tasklist) accepted");
    ok(calls.length === 1 && calls[0].signal === "panel_open" && calls[0].bucket === "tasklist" && calls[0].ts === fakeNow,
      "panel_open carries (panel_open, tasklist, epochMs)");

    // 防重复：窗内再次触发同面板应被去重
    fakeNow += 100;
    ok(!tap.notePanelOpen("tasklist"), "duplicate panel_open(tasklist) within 500ms suppressed");
    ok(calls.length === 1, "suppressed duplicate emits zero bridge calls");

    // 窗外再次打开允许记录
    fakeNow += 600;
    ok(tap.notePanelOpen("tasklist"), "panel_open(tasklist) after 500ms window accepted");
    ok(calls.length === 2, "post-window panel_open emits second call");

    // 隐私守卫：路径/内容/未知 id 全部拒收
    ok(!tap.notePanelOpen("C:\\Users\\alice\\secret.db"), "Windows path rejected by panel_open allowlist");
    ok(!tap.notePanelOpen("/etc/passwd"), "POSIX path rejected by panel_open allowlist");
    ok(!tap.notePanelOpen("unknown_panel"), "unknown panel id rejected");
    ok(!tap.noteDockTab("files/secret.go"), "path-like dock_tab rejected");
    ok(!tap.noteDockTab("nonexistent_tab"), "unknown dock_tab rejected");
    ok(calls.length === 2, "rejected privacy inputs produce zero bridge calls");
  }

  // ② dock_tab 切换与连续同 tab 防重
  {
    const { calls } = withBindings();
    ok(tap.noteDockTab("files"), "dock_tab(files) accepted");
    fakeNow += 50;
    ok(!tap.noteDockTab("files"), "duplicate consecutive dock_tab(files) within 200ms suppressed");
    ok(tap.noteDockTab("changed"), "dock_tab(changed) switch accepted");
    fakeNow += 10;
    ok(tap.noteDockTab("files"), "dock_tab(files) switch back from changed accepted");
    ok(calls.length === 3 && calls.map((c) => c.bucket).join(",") === "files,changed,files",
      "dock_tab sequence matches genuine switches only (files,changed,files)");
  }

  // ③ settingsTabToPanelId 映射校验
  {
    ok(tap.settingsTabToPanelId("model-stats") === "settings_model_stats", "hyphenated settings tab normalizes to settings_model_stats");
    ok(tap.settingsTabToPanelId("experimental") === "settings_experimental", "lab settings tab maps to settings_experimental");
    ok(tap.settingsTabToPanelId("../../etc/passwd") === null, "malicious settings tab maps to null");
  }

  // ④ 完整 observer 集成（store + DOM MutationObserver + 幂等安装防双报）
  {
    const { calls } = withBindings();
    useLayoutStore.setState({ workspacePanelOpen: false, terminalPanelOpen: false, rightDockMode: "context" });
    useAppNavigationStore.setState({ page: { kind: "workspace" } });
    useHistoryViewStore.setState({ histView: null });
    useOverlayStore.setState({ paletteOpen: false, shortcutsOpen: false });

    const dispose1 = installBeaconUsageTelemetry();
    const dispose2 = installBeaconUsageTelemetry();
    ok(dispose1 === dispose2, "installBeaconUsageTelemetry is idempotent (no duplicate subscriptions)");

    useLayoutStore.getState().setWorkspacePanelOpen(true);
    useLayoutStore.getState().setWorkspacePanelOpen(true);
    useLayoutStore.getState().setTerminalPanelOpen(true);
    useLayoutStore.getState().setRightDockMode("files");
    useLayoutStore.getState().setRightDockMode("files");
    useLayoutStore.getState().setRightDockMode("subagents");

    useAppNavigationStore.getState().openPage({ kind: "settings", tab: "experimental" });
    useAppNavigationStore.getState().openPage({ kind: "settings", tab: "experimental" });
    useAppNavigationStore.getState().openPage({ kind: "settings", tab: "updates" });
    useAppNavigationStore.getState().openPage({ kind: "trash" });
    useAppNavigationStore.getState().openPage({ kind: "automation" });

    useHistoryViewStore.getState().setHistView({ kind: "active", sessions: [] } as never);
    useOverlayStore.getState().setPaletteOpen(true);
    useOverlayStore.getState().setShortcutsOpen(true);

    const tl = document.createElement("div");
    tl.setAttribute("role", "dialog");
    tl.setAttribute("data-testid", "tl-panel");
    document.body.appendChild(tl);
    const inbox = document.createElement("div");
    inbox.setAttribute("role", "dialog");
    inbox.className = "collab-inbox-panel";
    document.body.appendChild(inbox);
    await new Promise((r) => setTimeout(r, 10));

    // Keeping mounted while unrelated nodes mutate must NOT double-report
    const unrelated = document.createElement("div");
    document.body.appendChild(unrelated);
    await new Promise((r) => setTimeout(r, 10));

    dispose1();
    tl.remove();
    inbox.remove();
    unrelated.remove();

    const pairs = calls.map((c) => `${c.signal}/${c.bucket}`);
    const expected = [
      "panel_open/workspace",
      "panel_open/terminal",
      "dock_tab/files",
      "dock_tab/subagents",
      "panel_open/settings_experimental",
      "panel_open/settings_updates",
      "panel_open/trash",
      "panel_open/heartbeat",
      "panel_open/history",
      "panel_open/command_palette",
      "panel_open/shortcuts",
      "panel_open/tasklist",
      "panel_open/collab_inbox",
    ];
    for (const want of expected) {
      const count = pairs.filter((p) => p === want).length;
      ok(count === 1, `observer emitted ${want} exactly once (got ${count})`);
    }
    ok(pairs.length === expected.length, `total observer emissions = ${pairs.length}, want ${expected.length} (zero duplicates)`);
  }

  // ⑤ 缺失 binding / reject 零冒泡 + main.tsx 动态 import 门禁
  {
    g.window.go = { main: { App: {} } };
    tap.__resetBeaconUsageForTest(nowFn);
    let threw = false;
    try {
      ok(!tap.notePanelOpen("history"), "missing binding returns false silently");
      ok(!tap.noteDockTab("files"), "missing binding dock_tab returns false silently");
    } catch {
      threw = true;
    }
    ok(!threw, "missing binding never throws");

    let rejected = false;
    g.window.go = {
      main: {
        App: {
          RecordBeaconUsage: () => {
            rejected = true;
            return Promise.reject(new Error("bridge down"));
          },
        },
      },
    };
    tap.__resetBeaconUsageForTest(nowFn);
    tap.notePanelOpen("terminal");
    await new Promise((r) => setTimeout(r, 5));
    ok(rejected, "rejected promise handled silently without unhandled rejection");

    ok(
      !/from "\.\/lib\/beaconUsageTelemetry/.test(mainTsx) &&
        /import\("\.\/lib\/beaconUsageTelemetryInstall"\)/.test(mainTsx),
      "main.tsx uses dynamic import only (zero initial bundle impact)",
    );
    ok(
      /requestAnimationFrame\(\(\) => \{[\s\S]*beaconUsageTelemetryInstall/.test(mainTsx),
      "install wired inside post-first-frame rAF",
    );
  }

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

void main();

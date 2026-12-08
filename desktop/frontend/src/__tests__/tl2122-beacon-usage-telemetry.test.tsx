// Run: node scripts/tsx-test.mjs src/__tests__/tl2122-beacon-usage-telemetry.test.tsx
//
// tl2122 验收测试（beacon 遥测补采三信号·前端埋点面）：
//  ① lib/beaconUsageTelemetry：panel_open/dock_tab 两信号仅携 (signal, bucket,
//     timestamp)——闭集 id 词表（含 settings_ 前缀 pane 族），零内容零路径；
//  ② window.go.main.App.RecordBeaconUsage 缺失时静默（浏览器 dev / 测试替身
//     零异常零调用），且一次探针失败后本会话闩死不再重试；
//  ③ binding promise 拒绝绝不冒泡（fire-and-forget）；
//  ④ Go 侧 telemetry_usage_tl2122_test.go 承担回环/默认关/fail-closed/去重/
//     实验室组快照断言（本文件仅前端面，Go 面见交付报告）。

import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

// DOM surface for the tap module (window/document globals; tl2113 JSDOM 先例).
const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://localhost/" });
const win = dom.window as unknown as Record<string, unknown>;
if (typeof globalThis.window === "undefined") {
  (globalThis as unknown as Record<string, unknown>).window = win;
  (globalThis as unknown as Record<string, unknown>).document = win.document;
}
const g = globalThis as unknown as { window: { go?: unknown } };

import {
  __resetBeaconUsageForTest,
  noteDockTab,
  notePanelOpen,
  type UsagePanelId,
} from "../lib/beaconUsageTelemetry";

const here = dirname(fileURLToPath(import.meta.url));
const installTs = readFileSync(join(here, "..", "lib", "beaconUsageTelemetryInstall.ts"), "utf8");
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
  __resetBeaconUsageForTest();
  return { calls };
}

async function main() {
  process.stdout.write("tl2122 beacon usage telemetry — frontend tap\n");

  // ① panel_open：仅 id+时间戳，信号名固定
  {
    const { calls } = withBindings();
    notePanelOpen("tasklist");
    ok(calls.length === 1, "panel_open emits exactly one record call");
    ok(calls[0].signal === "panel_open", "signal name is panel_open");
    ok(calls[0].bucket === "tasklist", "bucket is the panel id (closed vocabulary)");
    ok(typeof calls[0].ts === "number" && calls[0].ts > 0, "carries a positive epoch-ms timestamp");
  }

  // ① dock_tab：tab id 直传
  {
    const { calls } = withBindings();
    noteDockTab("files");
    ok(calls.length === 1 && calls[0].signal === "dock_tab" && calls[0].bucket === "files",
      "dock_tab carries (dock_tab, files)");
  }

  // ① settings pane 词表（settings_ 前缀族）
  {
    const { calls } = withBindings();
    const pane: UsagePanelId = "settings_updates";
    notePanelOpen(pane);
    ok(calls[0].bucket === "settings_updates", "settings pane rides the settings_ prefix vocabulary");
  }

  // ② binding 缺失 → 静默 + 闩死
  {
    g.window.go = { main: { App: {} } };
    __resetBeaconUsageForTest();
    let threw = false;
    try {
      notePanelOpen("history");
      noteDockTab("subagents");
    } catch {
      threw = true;
    }
    ok(!threw, "missing binding: calls never throw");
    // 闩死后即使 binding 出现也不再调用（每会话一次探针）
    let laterCalls = 0;
    g.window.go = {
      main: {
        App: {
          RecordBeaconUsage: () => {
            laterCalls += 1;
            return Promise.resolve();
          },
        },
      },
    };
    notePanelOpen("trash");
    ok(laterCalls === 0, "latched off after the first missing-binding probe (one probe per session)");
  }

  // ② window 未定义形态（浏览器外）也不抛
  {
    const savedGo = g.window.go;
    g.window.go = undefined;
    __resetBeaconUsageForTest();
    let threw = false;
    try {
      notePanelOpen("collab_hub");
    } catch {
      threw = true;
    }
    ok(!threw, "undefined binding surface: no throw");
    g.window.go = savedGo;
  }

  // ③ promise 拒绝不冒泡
  {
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
    __resetBeaconUsageForTest();
    let threw = false;
    try {
      notePanelOpen("terminal");
    } catch {
      threw = true;
    }
    await new Promise((resolve) => setTimeout(resolve, 5));
    ok(!threw && rejected, "rejected bridge promise never surfaces (fire-and-forget)");
  }

  // ④ install 模块：动态 import 面 + 挂点在首帧后（main.tsx rAF 内）
  {
    ok(
      !/from "\.\/beaconUsageTelemetry"/.test(mainTsx) && /import\("\.\/lib\/beaconUsageTelemetryInstall"\)/.test(mainTsx),
      "main.tsx only dynamic-imports the install module (zero initial-chunk cost)",
    );
    ok(
      /requestAnimationFrame\(\(\) => \{[\s\S]*beaconUsageTelemetryInstall/.test(mainTsx),
      "install point is the post-first-frame rAF (never blocks mount)",
    );
    ok(
      /import \{ notePanelOpen \} from "\.\/beaconUsageTelemetry";/.test(installTs),
      "install module statically binds only the tiny tap module",
    );
    ok(
      /role="dialog"/.test(installTs) && /data-testid="tl-panel"/.test(installTs),
      "overlay observer keys off role=dialog + stable testids (id vocabulary only)",
    );
  }

  // ⑤ BeaconUsagePanelSignals 组件存在且全部走动态 import
  {
    const signals = readFileSync(join(here, "..", "components", "BeaconUsagePanelSignals.tsx"), "utf8");
    ok(
      (signals.match(/import\("\.\/lib\/beaconUsageTelemetry"\)/g) || []).length === 4,
      "panel signals component dynamic-imports the tap module at all four panels",
    );
    ok(/"tasklist"/.test(signals) && /"resource"/.test(signals) && /"workflow"/.test(signals) && /"session_wall"/.test(signals),
      "panel ids stay inside the closed vocabulary");
  }

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

void main();

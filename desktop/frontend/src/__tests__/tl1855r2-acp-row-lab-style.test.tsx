// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl1855r2-acp-row-lab-style.test.tsx
//
// tl1855r2 acceptance pins — ACP 常驻监听行布局样式返修（包121 装机验收发现）；
// tl2493 换代：本行随「本地服务」页三卡化改药丸开关（styles.css:24139 的
// provider-capability-row__switch 固定药丸面 + tl2441 主题变量，原生 input
// role=switch、≥44×44 label 热区），与 tl2494/2495/2496 共用同一开关面。
// 本测试随件换代（旧入口断言更新），保留的语义面：
// ① 行解剖：标题+三态 hint 在左、药丸开关在右（lsp-card__head 布局，
//    label 热区承载 44×44 点击区）；
// ② tl1855 功能交付零回退：TierBadge 随节标题、hint 三态（err/运行地址/
//    待重启）、重启横幅（RestartDesktop）、键 experimental_acp_listen 经
//    SetExperimentalACPListen、乐观显示态——只动控件形态，语义零变化。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import type { AppBindings } from "../lib/bridge";
import type { SettingsView } from "../lib/settingsViewTypes";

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

console.log("\ntl1855r2 ACP row lab-style (tl2493 pill generation)");

// ── source-level pins（①药丸形态 + ②功能元素在源） ──
const localServerSource = readFileSync(new URL("../components/LocalServerPage.tsx", import.meta.url), "utf8");
const labSource = readFileSync(new URL("../components/ExperimentalLabSection.tsx", import.meta.url), "utf8");

// ① 控件=共用固定药丸：styles.css provider-capability-row__switch（tl2441
//    主题变量；tl2494/2495/2496 同款），原生 input + role=switch。
const PILL_SWITCH = 'className="provider-capability-row__switch"';
ok(
  labSource.includes('className="set-seg__btn'),
  "baseline sanity: lab rows still carry the set-seg segmented control (orphanHandling et al.)",
);
ok(
  localServerSource.includes(PILL_SWITCH) && localServerSource.includes('role="switch"'),
  "① the ACP control is the shared fixed pill switch (provider-capability-row__switch, native input, role=switch)",
);
// ① 行解剖：lsp-switch label 热区 ≥44×44，药丸 input 挂 acp-listen-toggle。
ok(
  localServerSource.includes('data-testid="acp-listen-toggle"') && localServerSource.includes('className="lsp-switch"'),
  "① the pill input keeps the acp-listen-toggle testid inside the ≥44×44 lsp-switch hit-area label",
);
// ① 受控绑定：checked={acpOn}（tl2493 形态；tl1855r2 旧负钉随药丸化翻正）。
ok(
  localServerSource.includes("checked={acpOn}") && localServerSource.includes("aria-label={t(\"settings.acpListen\")}"),
  "① the pill is a controlled switch (checked={acpOn}) with the stable accessible name settings.acpListen",
);
// ② TierBadge 随节标题（task562 专属断言同源，双保险钉）。
ok(
  localServerSource.includes("EXPERIMENT_FEATURE_TIERS.acpListen"),
  "② TierBadge (EXPERIMENT_FEATURE_TIERS.acpListen) still rides the section header (tl1855 delivery intact)",
);
// ② 重启横幅 + RestartDesktop。
ok(
  localServerSource.includes("settings-restart-banner") && localServerSource.includes("app.RestartDesktop()"),
  "② the restart-required banner with the RestartDesktop action survives (tl1855 delivery intact)",
);
// ② 键/setter：SetExperimentalACPListen 与乐观显示态。
ok(
  localServerSource.includes("app.SetExperimentalACPListen(") && localServerSource.includes("setAcpOnLocal("),
  "② SetExperimentalACPListen + optimistic local display state survive (semantics unchanged)",
);
// ② hint 三态键引用全保留。
ok(
  localServerSource.includes("settings.acpListen.notRunning")
    && localServerSource.includes("settings.acpListen.running")
    && localServerSource.includes("settings.acpListen.awaitRestart")
    && localServerSource.includes("settings.acpListenHint"),
  "② the three-state hint keys (err / running+addr / awaitRestart / default) all survive",
);

// ── render-level pins（①药丸 DOM 断言 + ②横幅/徽章/hint 实渲染） ──
const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;

const setCalls: boolean[] = [];
const restartCalls: number[] = [];
window.go = { main: { App: {
  async ServePoolStatus() {
    return { enabled: true, running: true, bind: "0.0.0.0:18789", addr: "0.0.0.0:18789", port: 18789, token: "t", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.5"] };
  },
  async ACPListenStatus() {
    return { running: true, addr: "127.0.0.1:18790", err: "" };
  },
  async SetExperimentalACPListen(next: boolean) {
    setCalls.push(next);
  },
  async RestartDesktop() {
    restartCalls.push(1);
  },
} as Partial<AppBindings> as AppBindings } };

const [{ createRoot }, { LocalServerPage }, { LocaleProvider }, { act }] = await Promise.all([
  import("react-dom/client"),
  import("../components/LocalServerPage"),
  import("../lib/i18n"),
  import("react"),
]);

const el = document.createElement("div");
document.body.appendChild(el);
const root = createRoot(el);
// s 快照注入 experimentalACPListen=true（SettingsPanel 注入路径）。
await act(async () => {
  root.render(
    <LocaleProvider>
      <LocalServerPage s={{ experimentalACPListen: true } as unknown as SettingsView} />
    </LocaleProvider>,
  );
  await new Promise((resolve) => setTimeout(resolve, 20));
});
await act(async () => {
  for (let i = 0; i < 6; i++) {
    await Promise.resolve();
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
});

const section = () => document.querySelector('[data-testid="acp-listen-section"]');
const pill = () => section()?.querySelector<HTMLInputElement>('input[data-testid="acp-listen-toggle"]');

// ① 药丸解剖：role=switch、受控开态随快照、稳定可访问名称、44×44 热区。
ok(pill() !== null && pill()?.getAttribute("role") === "switch", "① the ACP control renders a native input with role=switch");
ok(pill()?.checked === true, "① the pill echoes the SAVED snapshot (experimentalACPListen=true → checked)");
ok(pill()?.getAttribute("aria-label") !== null, "① the pill carries a stable accessible name (aria-label)");
ok(pill()?.closest(".lsp-switch") !== null, "① the pill sits inside the ≥44×44 lsp-switch hit-area label");
ok(pill()?.classList.contains("provider-capability-row__switch") === true, "① the pill input reuses the shared fixed switch face");
// ② TierBadge 随节标题实渲染。
ok(section()?.querySelector(".settings-section__header [data-lab-tier]") !== null, "② the tier badge renders in the section header");
// ② hint 三态之「监听中：addr」实渲染（值随 ACPListenStatus mock）。
ok(
  (section()?.querySelector('[data-testid="acp-listen-status"]')?.textContent ?? "").includes("127.0.0.1:18790"),
  "② the running-state hint renders with the live listen addr",
);

// ② 点击药丸 → setter 落显式 false（click 目标=label 内 input；jsdom 原生
//    checkbox click 翻转 checked 并派发 change）、横幅出现、横幅按钮走
//    RestartDesktop。
await act(async () => {
  pill()?.click();
  await new Promise((resolve) => setTimeout(resolve, 20));
});
ok(setCalls.length === 1 && setCalls[0] === false, "② clicking the pill (on→off) calls SetExperimentalACPListen(false) — same key/setter");
const banner = section()?.querySelector(".settings-restart-banner[role=status]");
ok(banner !== null, "② the restart-required banner appears after a flip (tl1855 delivery intact)");
const bannerAction = banner?.querySelector<HTMLButtonElement>(".settings-restart-banner__action");
await act(async () => {
  bannerAction?.click();
  await new Promise((resolve) => setTimeout(resolve, 20));
});
ok(restartCalls.length === 1, "② the banner action calls RestartDesktop");

// ② 乐观显示态：翻转后药丸回落关（快照 s=true ⊕ 本地 false），语义与 tl1855 一致。
ok(pill()?.checked === false, "② optimistic state moves the pill to off after the flip (no stale visual)");

root.unmount();
el.remove();

process.stdout.write(`\n  ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);

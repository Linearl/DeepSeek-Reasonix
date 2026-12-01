// Task 342 / tl1901: the CDP debug port family pin — restored-switch shape.
//
// tl1741（用户 20261121 三拍）撤开关 → tl1901（用户 20261130 四拍 / 宪法判据
// D13）恢复：CDP 是本机可被利用的攻击面 + 非普遍需求 ⇒ 正确默认是关（ships
// off），开关归位「设置 → 本地服务」页（ACP 常驻监听下方），stable 徽章，
// 不进实验室（实验室 stable 档 = 默认开 + UI 锁定的展示面，与默认关语义冲突）。
// 本钉锁恢复形的每一个面：
//   ① config 层：Go struct 字段 / edit.go setter / render 渲染行 /
//     labFeatureTiers stable 条目回归；deprecated WARN 条目撤（键回来了，
//     存量手写 true/false 正常生效，不得再告警）；
//   ② boot 层：条件武装——开关关 = 零 setenv / 零 endpoint 文件（浏览器参数
//     与网络行为逐字节不变）；开关开 = 维持 loopback-only 随机端口安全姿态；
//     行为钉在 desktop/cdp_debug_port_test.go（off 态 env/file 干净 + on 态
//     pending 落盘 + 缺省配置读 false）；
//   ③ UI 层：LocalServerPage 有 cdp-debug-port-section 且位于 acp-listen-
//     section 之后、TierBadge=stable、set-seg 开/关两态、绑定 setter、
//     bridge 声明在位；
//   ④ 实验室层：双布局源无 cdpDebugPort 行（不回归到实验室）、labLightKeys
//     无谓词、ExperimentalLabSection 无接线；
//   ⑤ 文案：三语 hint 与实际行为一致（默认关闭 + 重启生效 + loopback 随机
//     端口 + endpoint 落盘；无「默认关闭」与常开并存）。
//
// 本文件曾三代同堂：旧形钉（9 断言 7 红）→ tl1741x 退役新形钉（14 断言）→
// tl1901 开关恢复形钉。
import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";
import { createElement } from "react";
import { createRoot } from "react-dom/client";
import { JSDOM } from "jsdom";
import type { AppBindings } from "../lib/bridge";

let passed = 0;
function ok(cond: boolean, label: string) {
  if (!cond) {
    process.stderr.write(`FAIL ${label}\n`);
    process.exitCode = 1;
    return;
  }
  passed += 1;
  process.stdout.write(`  PASS  ${label}\n`);
}

const here = path.dirname(fileURLToPath(import.meta.url));
const frontendRoot = path.resolve(here, "..", "..");
const repoRoot = path.resolve(frontendRoot, "..", "..");
const labLayout = fs.readFileSync(
  path.join(frontendRoot, "src/lab/labLayoutDefault.ts"),
  "utf8",
);
const labYaml = fs.readFileSync(
  path.join(frontendRoot, "src/lab/lab-layout.yaml"),
  "utf8",
);
const labLightKeys = fs.readFileSync(
  path.join(frontendRoot, "src/lab/labLightKeys.ts"),
  "utf8",
);
const labSection = fs.readFileSync(
  path.join(frontendRoot, "src/components/ExperimentalLabSection.tsx"),
  "utf8",
);
const view = fs.readFileSync(path.join(frontendRoot, "src/lib/settingsViewTypes.ts"), "utf8");
const typesTs = fs.readFileSync(path.join(frontendRoot, "src/lib/types.ts"), "utf8");
const bridge = fs.readFileSync(path.join(frontendRoot, "src/lib/bridge.ts"), "utf8");
const localServerPage = fs.readFileSync(
  path.join(frontendRoot, "src/components/LocalServerPage.tsx"),
  "utf8",
);
const desktopPreferences = fs.readFileSync(
  path.join(repoRoot, "internal/config/desktop_preferences.go"),
  "utf8",
);
const render = fs.readFileSync(
  path.join(repoRoot, "internal/config/render.go"),
  "utf8",
);
const editGo = fs.readFileSync(
  path.join(repoRoot, "internal/config/edit.go"),
  "utf8",
);
const keyWarn = fs.readFileSync(
  path.join(repoRoot, "internal/config/config_key_warn.go"),
  "utf8",
);
const cdpGo = fs.readFileSync(
  path.join(repoRoot, "desktop/cdp_debug_port.go"),
  "utf8",
);
const cdpGoTest = fs.readFileSync(
  path.join(repoRoot, "desktop/cdp_debug_port_test.go"),
  "utf8",
);
const appLifecycle = fs.readFileSync(
  path.join(repoRoot, "desktop/app_lifecycle.go"),
  "utf8",
);
const settingsApp = fs.readFileSync(
  path.join(repoRoot, "desktop/settings_app.go"),
  "utf8",
);
const settingsPreferences = fs.readFileSync(
  path.join(repoRoot, "desktop/settings_preferences.go"),
  "utf8",
);
const zh = fs.readFileSync(path.join(frontendRoot, "src/locales/zh.ts"), "utf8");
const en = fs.readFileSync(path.join(frontendRoot, "src/locales/en.ts"), "utf8");
const zhTw = fs.readFileSync(path.join(frontendRoot, "src/locales/zh-TW.ts"), "utf8");

// ── ① config 层：键 + setter + 渲染行 + 档位表条目回归；WARN 撤 ──
ok(
  desktopPreferences.includes('ExperimentalCDPDebugPort bool `toml:"experimental_cdp_debug_port"`'),
  "config struct carries ExperimentalCDPDebugPort (ships off via zero value)",
);
ok(
  editGo.includes("func (c *Config) SetExperimentalCDPDebugPort"),
  "config edit.go defines SetExperimentalCDPDebugPort",
);
ok(
  render.includes("experimental_cdp_debug_port = %v"),
  "config render table lists the experimental_cdp_debug_port row (fixed-key-set)",
);
ok(
  render.includes('{"cdpDebugPort", LabTierStable, []string{"experimental_cdp_debug_port"}}'),
  "labFeatureTiers carries the cdpDebugPort=stable entry",
);
ok(
  !keyWarn.includes('"desktop.experimental_cdp_debug_port"'),
  "deprecated-key list no longer carries desktop.experimental_cdp_debug_port (tl1901: the key is back, handwritten true/false just work)",
);
ok(
  settingsApp.includes('ExperimentalCDPDebugPort  bool   `json:"experimentalCDPDebugPort"`') &&
    settingsPreferences.includes("func (a *App) SetExperimentalCDPDebugPort"),
  "both settings views + the App setter carry the restored readback/setter",
);

// ── ② boot 层：条件武装（关=零行为；开=安全姿态不变）──
ok(
  cdpGo.includes("enabled := cdpDebugEnabledForBoot()") &&
    cdpGo.includes("if !enabled {"),
  "prepareCDPDebugEndpoint reads the config gate and takes the off path first",
);
ok(
  cdpGo.includes("func cdpDebugPortBrowserArg(enabled bool) string") &&
    cdpGo.includes("if !enabled {\n\t\treturn \"\"\n\t}"),
  "browser arg is conditional — off returns no argument at all",
);
ok(
  cdpGo.includes("--remote-debugging-port=0"),
  "armed path keeps the loopback-only random port posture (--remote-debugging-port=0)",
);
ok(
  appLifecycle.includes("if cdpDebugEnabledForBoot() {") &&
    appLifecycle.includes("publishCDPDebugEndpoint()"),
  "endpoint publishing is gated on the same boot switch (no 20s poll when off)",
);
ok(
  cdpGoTest.includes("func TestPrepareCDPDebugEndpointOffKeepsEnvClean") &&
    cdpGoTest.includes("func TestPrepareCDPDebugEndpointOnArmsEnvAndPendingFile") &&
    cdpGoTest.includes("func TestCDPDebugEnabledForBootDefaultsOff"),
  "Go behaviour pins exist: off keeps env+fs clean, on arms pending file, missing config reads off",
);

// ── ③ UI 层：本地服务页 section（ACP 下方）+ 徽章 + 分段控件 + setter ──
ok(
  localServerPage.includes('data-testid="cdp-debug-port-section"') &&
    localServerPage.indexOf('data-testid="cdp-debug-port-section"') >
      localServerPage.indexOf('data-testid="acp-listen-section"'),
  "the Local-server page hosts cdp-debug-port-section BELOW acp-listen-section",
);
ok(
  localServerPage.includes("EXPERIMENT_FEATURE_TIERS.cdpDebugPort"),
  "the section header badges the stable tier (TierBadge)",
);
ok(
  localServerPage.includes("set-seg") &&
    localServerPage.includes('t(on ? "settings.cdpDebugPort.on" : "settings.cdpDebugPort.off")'),
  "the row carries the set-seg on/off segmented control bound to both states",
);
ok(
  localServerPage.includes("app.SetExperimentalCDPDebugPort(") &&
    localServerPage.includes("setCdpOnLocal("),
  "the row binds app.SetExperimentalCDPDebugPort with optimistic local display state",
);
ok(
  localServerPage.includes("settings-restart-banner") &&
    (localServerPage.match(/settings-restart-banner/g) ?? []).length >= 2,
  "the CDP section carries its own restart-required banner (ACP banner unchanged)",
);
ok(
  bridge.includes("SetExperimentalCDPDebugPort(enabled: boolean): Promise<void>;"),
  "the bridge declares SetExperimentalCDPDebugPort",
);
ok(
  view.includes("experimentalCDPDebugPort?: boolean;") &&
    typesTs.includes("experimentalCDPDebugPort?: boolean;"),
  "both TS settings views carry the restored field (81/123 two-view lesson)",
);

// ── ④ 实验室层：双布局源无行、无谓词、无接线（不回归到实验室）──
ok(
  !labLayout.includes("cdpDebugPort") &&
    !labYaml.includes("cdpDebugPort") &&
    !labYaml.includes("experimental_cdp_debug_port"),
  "neither layout source carries a cdpDebugPort row (default-off switch stays out of Lab)",
);
ok(
  !labLightKeys.includes("experimentalCDPDebugPort: (s: SettingsView)"),
  "labLightKeys has no predicate for the CDP switch",
);
ok(
  !labSection.includes("SetExperimentalCDPDebugPort") &&
    !labSection.includes("lab-toggle-cdpDebugPort") &&
    !labSection.includes('labLabel("cdpDebugPort"'),
  "the lab section wires no CDP row (display row removed with the switch restored)",
);

// ── ⑤ 文案：三语 hint 与实际行为一致 ──
const hint = (src: string) => {
  const m = src.match(/"settings\.cdpDebugPortHint": "([^"]+)"/);
  return m ? m[1] : "";
};
ok(
  hint(zh).includes("默认关闭") && hint(zh).includes("127.0.0.1") && hint(zh).includes("cdp-endpoint.txt") && hint(zh).includes("逐字节不变"),
  "zh hint: 默认关闭 + loopback + endpoint file + byte-for-byte unchanged when off",
);
ok(
  hint(en).includes("Off by default") && hint(en).includes("127.0.0.1") && hint(en).includes("cdp-endpoint.txt"),
  "en hint: off by default + loopback + endpoint file",
);
ok(
  hint(zhTw).includes("預設關閉") && hint(zhTw).includes("127.0.0.1") && hint(zhTw).includes("cdp-endpoint.txt"),
  "zh-TW hint: 預設關閉 + loopback + endpoint file",
);
ok(
  !hint(zh).includes("没有此功能的版本") && !hint(en).includes("build without the feature"),
  "no stale claim of being identical to a feature-less build (tl1901 copy fix)",
);

// ── ⑥ DOM 实渲染验收（验收②：位于 ACP 下方、带 stable 徽章、默认关、翻转落值+弹重启横幅）──
{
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

  const cdpCalls: boolean[] = [];
  window.go = {
    main: {
      App: {
        async ServePoolStatus() {
          return { enabled: false, running: false, bind: "", addr: "", port: 18789, token: "", listen: "", lan_hosts: [], base_override: "" };
        },
        async ACPListenStatus() {
          return { enabled: false, port: 0, running: false, addr: "", err: "" };
        },
        async SetExperimentalCDPDebugPort(next: boolean) {
          cdpCalls.push(next);
        },
        async RestartDesktop() {},
      } as Partial<AppBindings> as AppBindings,
    },
  };

  const [{ LocalServerPage }, { LocaleProvider }, { act }] = await Promise.all([
    import("../components/LocalServerPage"),
    import("../lib/i18n"),
    import("react"),
  ]);

  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  await act(async () => {
    root.render(
      createElement(
        LocaleProvider,
        { children: createElement(LocalServerPage) },
      ),
    );
    await new Promise((resolve) => setTimeout(resolve, 20));
  });

  const acpSection = document.querySelector('[data-testid="acp-listen-section"]');
  const cdpSection = document.querySelector('[data-testid="cdp-debug-port-section"]');
  ok(
    acpSection !== null &&
      cdpSection !== null &&
      (acpSection.compareDocumentPosition(cdpSection) & dom.window.Node.DOCUMENT_POSITION_FOLLOWING) !== 0,
    "DOM: cdp-debug-port-section renders below acp-listen-section",
  );
  const tierEl = cdpSection?.querySelector(".settings-section__header [data-lab-tier]");
  ok(
    tierEl != null && tierEl.getAttribute("data-lab-tier") === "stable",
    "DOM: cdp-debug-port-section header carries TierBadge with data-lab-tier=stable",
  );
  const segButtons = Array.from(cdpSection?.querySelectorAll("button.set-seg__btn") ?? []);
  ok(
    segButtons.length === 2 &&
      segButtons[0]?.classList.contains("set-seg__btn--on") &&
      !segButtons[1]?.classList.contains("set-seg__btn--on"),
    "DOM: default state renders Off lit and On dark (ships off)",
  );

  // 点击「开」→ 调 SetExperimentalCDPDebugPort(true) + 乐观态切开 + 重启横幅出现。
  await act(async () => {
    (segButtons[1] as HTMLButtonElement).click();
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  ok(
    cdpCalls.length === 1 && cdpCalls[0] === true &&
      segButtons[1]?.classList.contains("set-seg__btn--on") &&
      cdpSection?.querySelector(".settings-restart-banner[role=status]") !== null,
    "DOM: clicking On calls SetExperimentalCDPDebugPort(true), lights On, and shows the restart banner",
  );

  // 点击「关」→ 调 SetExperimentalCDPDebugPort(false) + 乐观态切关。
  await act(async () => {
    (segButtons[0] as HTMLButtonElement).click();
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  ok(
    cdpCalls.length === 2 && cdpCalls[1] === false &&
      segButtons[0]?.classList.contains("set-seg__btn--on"),
    "DOM: clicking Off calls SetExperimentalCDPDebugPort(false) and lights Off",
  );

  await act(async () => {
    root.unmount();
  });
  el.remove();
}

process.stdout.write(`\n${passed} passed\n`);
if (process.exitCode) process.exit(1);

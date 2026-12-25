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
import { JSDOM } from "jsdom";
import type { AppBindings } from "../lib/bridge";
import type { SettingsView } from "../lib/settingsViewTypes";
import type { ReactElement } from "react";

let passed = 0;
// tl2493: the fixed pill-switch face shared across the Local-services cards.
const PILL_SWITCH_CLASS = 'className="provider-capability-row__switch"';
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
  path.join(repoRoot, "desktop/internal/desktop/devtools/cdp_debug_port.go"),
  "utf8",
);
const cdpGoTest = fs.readFileSync(
  path.join(repoRoot, "desktop/internal/desktop/devtools/cdp_debug_port_test.go"),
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
// tl2058/tl2065：双 settings 视图结构迁 internal/desktop/settingsview/views.go
// ——视图字段正钉并集读（rot154 批2）。
const settingsViewGo = fs.readFileSync(
  path.join(repoRoot, "desktop/internal/desktop/settingsview/views.go"),
  "utf8",
);
const settingsPreferences = fs.readFileSync(
  path.join(repoRoot, "desktop/binds_settings.go"),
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
  render.includes('{"cdpDebugPort", LabTierStable, []string{"experimental_cdp_debug_port", "cdp_debug_port"}, "dev-debug"}'),
  "labFeatureTiers carries the cdpDebugPort=stable entry",
);
ok(
  !keyWarn.includes('"desktop.experimental_cdp_debug_port"'),
  "deprecated-key list no longer carries desktop.experimental_cdp_debug_port (tl1901: the key is back, handwritten true/false just work)",
);
ok(
  (settingsApp + settingsViewGo).includes('ExperimentalCDPDebugPort  bool   `json:"experimentalCDPDebugPort"`') &&
    settingsPreferences.includes("func (a *App) SetExperimentalCDPDebugPort"),
  "both settings views + the App setter carry the restored readback/setter",
);

// ── ①b tl2061：端口偏好键族（单输入框，0=随机=默认零迁移 / 1-65535=固定）──
ok(
  desktopPreferences.includes('CDPDebugPort int `toml:"cdp_debug_port"`'),
  "config struct carries the CDPDebugPort family sub-key (tl2061; 0 = random default, zero migration)",
);
ok(
  editGo.includes("func (c *Config) SetCDPDebugPort(port int) error"),
  "config edit.go defines SetCDPDebugPort with 0-65535 range validation",
);
ok(
  render.includes("cdp_debug_port = %d"),
  "config render table lists the cdp_debug_port row (fixed-key-set family sub-key)",
);
ok(
  (settingsApp + settingsViewGo).includes('CDPDebugPort int `json:"cdpDebugPort"`') &&
    settingsPreferences.includes("func (a *App) SetCDPDebugPort(port int) error"),
  "both settings views + the App setter carry the port readback/setter (81/123 two-view lesson)",
);
ok(
  bridge.includes("SetCDPDebugPort(port: number): Promise<void>;"),
  "the bridge declares SetCDPDebugPort",
);
ok(
  view.includes("cdpDebugPort?: number;") && typesTs.includes("cdpDebugPort?: number;"),
  "both TS settings views carry the port field (81/123 two-view lesson)",
);
ok(
  localServerPage.includes('data-testid="cdp-debug-port-input"') &&
    localServerPage.includes('data-testid="cdp-debug-port-number"') &&
    localServerPage.includes('data-testid="cdp-debug-port-save"') &&
    localServerPage.includes("app.SetCDPDebugPort("),
  "the CDP section carries the single port input bound to app.SetCDPDebugPort",
);
ok(
  cdpGo.includes("func NormalizeCDPDebugPortPreference") &&
    cdpGo.includes("func CDPDebugPortPreferenceForBoot") &&
    cdpGo.includes("func cdpFixedPortBindable") &&
    cdpGo.includes("func CDPFixedPortServing") &&
    cdpGo.includes("clearStaleWebView2DebugPortFiles()"),
  "devtools carries the normalize/preference/pre-bind/probe surface (tl2061)",
);
ok(
  cdpGo.includes('slog.Warn("desktop: CDP fixed debug port occupied; falling back to random port'),
  "occupied fixed port falls back to random with a greppable WARN (never blocks startup)",
);
ok(
  cdpGoTest.includes("func TestPrepareCDPDebugEndpointFixedPortArmsFixedArg") &&
    cdpGoTest.includes("func TestPrepareCDPDebugEndpointOccupiedFixedPortFallsBackToRandom") &&
    cdpGoTest.includes("func TestPrepareCDPDebugEndpointExplicitZeroKeepsRandomPort") &&
    cdpGoTest.includes("func TestPrepareCDPDebugEndpointOutOfRangePortReadsAsRandom") &&
    cdpGoTest.includes("func TestCDPFixedPortServing"),
  "Go pins exist: fixed-port arm / occupied fallback / zero-random / out-of-range / probe truth",
);
// 端口文案三语 parity：四键齐 + hint 关键语义（1-65535 固定 + 占用 WARN 回退）在场。
for (const [name, src] of [["zh", zh], ["en", en], ["zh-TW", zhTw]] as const) {
  ok(
    src.includes('"settings.cdpDebugPort.portLabel"') &&
      src.includes('"settings.cdpDebugPort.portHint"') &&
      src.includes('"settings.cdpDebugPort.portInvalid"') &&
      src.includes('"settings.cdpDebugPort.portSave"'),
    `${name}: cdp port label/hint/invalid/save keys present`,
  );
  const portHint = (src.match(/"settings\.cdpDebugPort\.portHint": "([^"]+)"/) ?? [])[1] ?? "";
  ok(
    portHint.includes("1-65535") && portHint.includes("WARN"),
    `${name}: port hint carries 1-65535 fixed semantics + occupied WARN fallback`,
  );
}

// ── ② boot 层：条件武装（关=零行为；开=安全姿态不变）──
ok(
  cdpGo.includes("enabled := CDPDebugEnabledForBoot()") &&
    cdpGo.includes("if !enabled {"),
  "prepareCDPDebugEndpoint reads the config gate and takes the off path first",
);
ok(
  cdpGo.includes("func cdpDebugPortBrowserArg(enabled bool, port int) string") &&
    cdpGo.includes("if !enabled {\n\t\treturn \"\"\n\t}"),
  "browser arg is conditional — off returns no argument at all",
);
ok(
  cdpGo.includes("--remote-debugging-port=0"),
  "armed path keeps the loopback-only random port posture (--remote-debugging-port=0)",
);
ok(
  appLifecycle.includes("if devtools.CDPDebugEnabledForBoot() {") &&
    appLifecycle.includes("devtools.PublishCDPDebugEndpoint()"),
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
// tl2493 换代：分段控件随「本地服务」页三卡化改共用固定药丸
// （provider-capability-row__switch，原生 input role=switch + ≥44×44 热区，
// 与 tl2494/2495/2496 同一面）；键/优化态 setter 绑定不变。
ok(
  localServerPage.includes('role="switch"') &&
    localServerPage.includes(PILL_SWITCH_CLASS) &&
    localServerPage.includes("checked={cdpOn}"),
  "the CDP control is the shared fixed pill switch (native input, role=switch, checked={cdpOn})",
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

// ── ⑥ DOM 实渲染验收（验收②：位于 ACP 下方、带 stable 徽章、默认关、
//    翻转落值+弹重启横幅；tl2061 端口输入框）──
// 注意顺序：端口输入断言必须在任何离散 click 之前跑（实测判别：mount 后
// 的首个 input 事件正常触发 onChange；同一 root 处理过 click 之后再派发的
// input 事件会被 React 19 act 环境静默丢弃——tl1536 的 remount 形态是另一
// 个可行解，本文件取「先输入后点击」的顺序解）。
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
  const cdpPortCalls: number[] = [];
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
        async SetCDPDebugPort(port: number) {
          cdpPortCalls.push(port);
        },
        async RestartDesktop() {},
      } as Partial<AppBindings> as AppBindings,
    },
  };

  // react/react-dom MUST be imported after the JSDOM globals above are
  // installed: a static import initializes react-dom's event system against
  // the missing globals and silently drops every dispatched input event
  // (clicks still work, which makes this failure mode extra confusing —
  // tl1536-serve-qr.test.tsx is the reference for the correct order).
  const [{ createRoot }, { LocalServerPage }, { LocaleProvider }, { createElement, act }] = await Promise.all([
    import("react-dom/client"),
    import("../components/LocalServerPage"),
    import("../lib/i18n"),
    import("react"),
  ]);

  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  // tl2493：ACP/CDP 控件在 s 未读到时不可操作（不能假报关）——本 DOM 钉走
  // 生产注入路径，注入与旧分段钉同语义的快照（ships off + 端口 0）。
  const snapshot = { experimentalCDPDebugPort: false, cdpDebugPort: 0 } as unknown as SettingsView;
  await act(async () => {
    root.render(
      createElement(
        LocaleProvider,
        { children: createElement(LocalServerPage as unknown as (props: { s?: SettingsView | null }) => ReactElement, { s: snapshot }) },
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
  const cdpPill = cdpSection?.querySelector<HTMLInputElement>('input[data-testid="cdp-debug-port-toggle"]');
  ok(
    cdpPill != null && cdpPill.getAttribute("role") === "switch" && cdpPill.checked === false &&
      cdpPill.getAttribute("aria-label") !== null,
    "DOM: default state renders the pill switch OFF with a stable accessible name (ships off)",
  );

  // React 19.3 installs a value tracker on the node itself, so the classic
  // prototype-setter trick updates the tracker along with the value and the
  // change is deduped away. Assign directly, then lie to the tracker that the
  // value is still the old one — updateValueIfChanged then sees a change.
  const setNativeValue = (inp: HTMLInputElement, value: string) => {
    inp.value = value;
    const tracker = (inp as unknown as { _valueTracker?: { setValue: (v: string) => void } })._valueTracker;
    tracker?.setValue(value === "0" ? "" : "0");
    inp.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
  };

  // tl2061：端口输入框——默认 0（随机=零迁移）；落值走 SetCDPDebugPort +
  // 重启横幅；越界值报错不落值（先于一切 click 断言，见块首注意顺序）。
  const portInput = cdpSection?.querySelector<HTMLInputElement>('input[data-testid="cdp-debug-port-number"]');
  ok(
    portInput != null && portInput.value === "0",
    "DOM: the CDP port input renders with the default 0 (random, zero-migration)",
  );
  if (portInput) setNativeValue(portInput, "18234");
  const saveBtn = cdpSection?.querySelector<HTMLButtonElement>('button[data-testid="cdp-debug-port-save"]');
  ok(
    saveBtn != null && !saveBtn.disabled,
    "DOM: the save button arms once a draft differs from the stored port",
  );
  await act(async () => {
    saveBtn?.click();
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  ok(
    cdpPortCalls.length === 1 && cdpPortCalls[0] === 18234 &&
      cdpSection?.querySelector(".settings-restart-banner[role=status]") !== null,
    "DOM: saving 18234 calls SetCDPDebugPort(18234) and lights the restart banner",
  );
  await act(async () => {
    root.unmount();
  });
  el.remove();

  // 越界用例独立 mount（实测：同一 mount 内第二次「输入→点击」交互链的
  // onChange 会静默衰减，每 mount 首个输入交互恒可靠——tl1536 remount 形态）。
  const el2 = document.createElement("div");
  document.body.appendChild(el2);
  const root2 = createRoot(el2);
  await act(async () => {
    root2.render(
      createElement(
        LocaleProvider,
        { children: createElement(LocalServerPage as unknown as (props: { s?: SettingsView | null }) => ReactElement, { s: snapshot }) },
      ),
    );
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  const cdpSection2 = document.querySelector('[data-testid="cdp-debug-port-section"]');
  const badInput = cdpSection2?.querySelector<HTMLInputElement>('input[data-testid="cdp-debug-port-number"]');
  if (badInput) setNativeValue(badInput, "70000");
  const badSave = cdpSection2?.querySelector<HTMLButtonElement>('button[data-testid="cdp-debug-port-save"]');
  await act(async () => {
    badSave?.click();
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  ok(
    cdpPortCalls.length === 1 && document.querySelector(".settings-error") !== null,
    "DOM: an out-of-range port shows the invalid error (page-level banner) and is not saved",
  );

  await act(async () => {
    root2.unmount();
  });
  el2.remove();
}

process.stdout.write(`\n${passed} passed\n`);
if (process.exitCode) process.exit(1);

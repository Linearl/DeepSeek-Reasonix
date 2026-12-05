// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2022-speak-recovery.test.tsx
//
// tl2022：朗读 TTS 开关切换无声需重启——ABCD 四项修复的破坏即红钉面。
//
// 现象（用户 20261204 实测）：关 experimental_mimo_tts 后朗读无声，必须重启
// 才恢复系统 TTS。根因两条：①系统链 settle 唯一依赖 utterance.onend/onerror
// ——WebView2 引擎挂起（两回调都不来）时 speaking 卡 true，之后每次点击被判
// 「停止」→ 永久无声；②mimo cancelled 分支已 setSpeakingState(true) 却直接
// return 不 settle，closeQuickCard 也只 cancel 底层资源不清态。
//
// 修复钉面（验收四组一一对应）：
// A. 看门狗：stub 引擎 onend/onerror 均不触发 → 看门狗在窗口内 settle 且引擎
//    被重置（cancel+resume）；onend 正常到 → 看门狗解除不双结算；长 utterance
//    onstart 后窗口按长度放宽，合法长读不被阶段一窗口误杀；
// B. 泄漏修：mimo 播放中关卡片 → speaking 态归零、下次点击=开始（新合成请求
//    发出）；mimo 长播放中 ontimeupdate 心跳在位 → 时间跳变后点击仍是「停止」；
// C. 切链重置：paused=true 注入 → 进入链路先 resume 且照常出声；busy 引擎
//    cancel 后经微延时再入队；延时窗口内 stop → 不出声只结算；
// D. toggle 自愈：进度停滞 >10s 注入 → 点击执行开始（重启朗读）而非停止；
//    有进度心跳（onboundary/ontimeupdate）的长读 >10s 后点击仍是停止。
// + 双向切换接线钉：开→mimo 声、关→立即系统链、再开→立即 mimo 链（点击时
//   现读开关；真机音色/零重启体验待用户实测）。
// + gate-off 回归：关态走原系统链，队列/语音/文案语义与 tl1709/tl1815 一致
//   （那两族全绿由其自身套件承接，本文件钉关态路径在新分支下不漂移）。

import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot } from "react-dom/client";
import { TranscriptSelectionMenu, SPEAKING_STALE_MS } from "../components/TranscriptSelectionMenu";
import { LocaleProvider } from "../lib/i18n";
import { cancelMimoTts } from "../lib/mimoTts";
import { setMimoTtsEnabled } from "../lib/mimoTtsPreference";
import { cancelSpeech, setSpeakTimingForTests, speakSegments } from "../lib/speech";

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

function safeJson(value: unknown): string {
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${safeJson(expected)}, got ${safeJson(actual)}`);
}

function flushTimers(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.Element = dom.window.Element;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.PointerEvent = dom.window.MouseEvent as unknown as typeof PointerEvent;
  globalThis.MutationObserver = dom.window.MutationObserver;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  return dom;
}

// ── speechSynthesis stub（含 tl2022 引擎态注入面：paused/speaking/pending/resume）──

class FakeUtterance {
  text: string;
  lang = "";
  voice: unknown;
  onstart: (() => void) | null = null;
  onboundary: (() => void) | null = null;
  onend: (() => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(text: string) {
    this.text = text;
  }
}

type FakeVoice = { lang: string; name: string };

type EngineState = { paused: boolean; speaking: boolean; pending: boolean };

function installSpeechSynthesis(voices: FakeVoice[]) {
  const spoken: FakeUtterance[] = [];
  let cancelCount = 0;
  let resumeCount = 0;
  const engine: EngineState = { paused: false, speaking: false, pending: false };
  const synth = {
    getVoices: () => voices,
    speak: (utterance: FakeUtterance) => {
      spoken.push(utterance);
    },
    cancel: () => {
      cancelCount += 1;
      engine.speaking = false;
      engine.pending = false;
    },
    resume: () => {
      resumeCount += 1;
      engine.paused = false;
    },
    // tl2022 C 注入面：引擎态用可变属性挂在本体上，测试直接翻转。
    paused: engine.paused,
    speaking: engine.speaking,
    pending: engine.pending,
    addEventListener: () => {},
    removeEventListener: () => {},
  };
  const host = window as unknown as Record<string, unknown>;
  host.speechSynthesis = synth;
  host.SpeechSynthesisUtterance = FakeUtterance;
  return {
    voices,
    spoken,
    cancelCount: () => cancelCount,
    resumeCount: () => resumeCount,
    // 引擎态镜像：翻转这里并同步到 synth 属性（getter 直读 synth 更简单——
    // 断言用 engine 视图，注入直接改 synth.paused 等属性）。
    engine,
    synthRef: synth as unknown as Record<string, unknown>,
    endAll: () => {
      for (const utterance of [...spoken]) utterance.onend?.();
    },
  };
}

function removeSpeechSynthesis() {
  const host = window as unknown as Record<string, unknown>;
  delete host.speechSynthesis;
  delete host.SpeechSynthesisUtterance;
}

// ── Audio stub（tl1817 同款）────────────────────────────────────────────────
class FakeAudio {
  static instances: FakeAudio[] = [];
  src = "";
  onended: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onplaying: (() => void) | null = null;
  ontimeupdate: (() => void) | null = null;
  paused = true;
  playCalls = 0;
  constructor(src: string) {
    this.src = src;
    FakeAudio.instances.push(this);
  }
  play(): Promise<void> {
    this.playCalls += 1;
    this.paused = false;
    return Promise.resolve();
  }
  pause(): void {
    this.paused = true;
  }
  removeAttribute(_name: string): void {}
}

function installAudio(): void {
  (globalThis as unknown as Record<string, unknown>).Audio = FakeAudio;
}

function uninstallAudio(): void {
  delete (globalThis as unknown as Record<string, unknown>).Audio;
  FakeAudio.instances = [];
}

// ── go 桥 stub（tl1817 同款）────────────────────────────────────────────────
type GoBridgeStub = {
  synthesizeCalls: string[];
  synthesizeImpl: (text: string) => Promise<string>;
};

function installGoBridge(): GoBridgeStub {
  const stub: GoBridgeStub = {
    synthesizeCalls: [],
    synthesizeImpl: async (text: string) => {
      stub.synthesizeCalls.push(text);
      return "ZmFrZS1hdWRpby1kYXRh";
    },
  };
  const goHost = {
    main: {
      App: {
        MimoTtsSynthesize: (text: string) => stub.synthesizeImpl(text),
        MimoTtsStatus: () => Promise.resolve({ available: true, endpoint: "https://api.xiaomimimo.com/v1", keyEnv: "MIMO_API_KEY" }),
        SetExperimentalMimoTts: () => Promise.resolve(),
      },
    },
  };
  (window as unknown as Record<string, unknown>).go = goHost;
  return stub;
}

function removeGoBridge(): void {
  delete (window as unknown as Record<string, unknown>).go;
}

// ── 组件层 helpers（tl1817 同款骨架）─────────────────────────────────────────

function selectNodeText(node: Node) {
  const range = document.createRange();
  range.selectNodeContents(node);
  const selection = document.getSelection();
  selection?.removeAllRanges();
  selection?.addRange(range);
}

async function openToolbar(target: HTMLElement) {
  selectNodeText(target.firstChild as Node);
  await act(async () => {
    target.dispatchEvent(new window.MouseEvent("pointerup", { bubbles: true, button: 0 }));
    await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
    await flushTimers();
    await flushTimers();
  });
}

function toolbarButtons(): HTMLButtonElement[] {
  return [...(document.querySelector<HTMLElement>('.transcript-selection-action[data-surface="transcript"]')?.querySelectorAll<HTMLButtonElement>("button") ?? [])];
}

function speakButton(): HTMLButtonElement | null {
  return toolbarButtons().find((button) => button.dataset.selectionSpeakAction === "toggle") ?? null;
}

function resultCard(): HTMLElement | null {
  return document.querySelector<HTMLElement>(".transcript-selection-result-card");
}

async function renderMenu() {
  const root = createRoot(document.getElementById("root") as HTMLElement);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TranscriptSelectionMenu
          onAddToChat={(text: string) => void text}
          onQuickAction={async () => "RESULT:stub"}
          quickActionsEnabled
        />
      </LocaleProvider>,
    );
    await flushTimers();
  });
  return root;
}

const SELECTION_TEXT = "需要朗读的选中文本内容";

async function clickSpeak(): Promise<void> {
  await act(async () => {
    speakButton()?.click();
    await flushTimers();
    await flushTimers();
  });
}

async function componentScenario(options: { gate: boolean; voices: FakeVoice[] }) {
  const dom = installDom();
  (window as unknown as Record<string, unknown>).runtime = {};
  installAudio();
  const speech = installSpeechSynthesis(options.voices);
  const bridge = installGoBridge();
  setMimoTtsEnabled(options.gate);
  const root = await renderMenu();
  document.body.insertAdjacentHTML("beforeend", `<div class="msg__body"><span id="sel-target">${SELECTION_TEXT}</span></div>`);
  const target = document.getElementById("sel-target") as HTMLElement;
  await openToolbar(target);
  return { dom, root, speech, bridge, cleanup: async () => {
    // 收尾先在 act 内结算残余队列：清掉未触发的看门狗定时器，避免它晚点落
    // 在后续块里对已卸载组件 setState（act 噪音）。
    await act(async () => {
      speech.endAll();
      setMimoTtsEnabled(false);
      cancelMimoTts();
      cancelSpeech();
      root.unmount();
      await flushTimers();
    });
    uninstallAudio();
    removeGoBridge();
    removeSpeechSynthesis();
  } };
}

console.log("\ntl2022 speak recovery");

// ── 验收①（A 看门狗）：stub 引擎 onend/onerror 均不触发 → 窗口内 settle + 引擎重置 ──
{
  const dom = installDom();
  setSpeakTimingForTests({ watchdogBaseMs: 40 });
  const speech = installSpeechSynthesis([{ lang: "en-US", name: "English" }]);

  let done = 0;
  speakSegments([{ text: "hung engine, no callbacks ever", lang: "en-US" }], () => {
    done += 1;
  });
  eq(speech.spoken.length, 1, "watchdog A: the utterance queues normally");
  eq(done, 0, "watchdog A: no settle while the engine stays silent");
  await sleep(150);
  eq(done, 1, "watchdog A: settles without onend/onerror (no restart needed)");
  ok(speech.cancelCount() >= 2, "watchdog A: engine reset cancels the dead queue (entry + watchdog)");
  ok(speech.resumeCount() >= 1, "watchdog A: engine reset resumes the stuck synth");

  // 对偶钉：onend 正常到达 → settle 即解除看门狗，不再补一枪。
  let done2 = 0;
  speakSegments([{ text: "ends naturally", lang: "en-US" }], () => {
    done2 += 1;
  });
  speech.spoken[speech.spoken.length - 1]?.onend?.();
  eq(done2, 1, "watchdog A: natural onend settles exactly once");
  await sleep(120);
  eq(done2, 1, "watchdog A: the watchdog is disarmed after settle (no double-fire)");

  // 对偶钉：长 utterance onstart 后窗口按长度放宽——阶段一短窗口不误杀合法长读。
  let done3 = 0;
  speakSegments([{ text: "长".repeat(300), lang: "zh-CN" }], () => {
    done3 += 1;
  });
  speech.spoken[speech.spoken.length - 1]?.onstart?.();
  await sleep(150);
  eq(done3, 0, "watchdog A: a started long utterance is not cut by the phase-1 window");
  speech.spoken[speech.spoken.length - 1]?.onend?.();
  eq(done3, 1, "watchdog A: the long utterance still settles on its own end");

  setSpeakTimingForTests({});
  dom.window.close();
}

// ── 验收③（C 切链重置）单元层：busy 引擎经微延时入队；延时窗口内 stop → 只结算不出声 ──
{
  const dom = installDom();
  setSpeakTimingForTests({ afterCancelDelayMs: 30 });
  const speech = installSpeechSynthesis([{ lang: "en-US", name: "English" }]);

  // busy 引擎：cancel 后不立即 speak——微延时后入队（消 cancel-then-speak 竞态）。
  (speech.synthRef as Record<string, unknown>).speaking = true;
  let done = 0;
  speakSegments([{ text: "after a busy cancel", lang: "en-US" }], () => {
    done += 1;
  });
  eq(speech.spoken.length, 0, "chain reset C: a busy engine does not speak synchronously after cancel");
  await sleep(100);
  eq(speech.spoken.length, 1, "chain reset C: the fresh queue lands after the settle gap");
  speech.spoken[0]?.onend?.();
  eq(done, 1, "chain reset C: settles on end after the delayed start");

  // 延时窗口内 stop：epoch 作废 → 不出声，结算照常落地（stop means stop）。
  (speech.synthRef as Record<string, unknown>).speaking = true;
  let done2 = 0;
  speakSegments([{ text: "cancelled inside the gap", lang: "en-US" }], () => {
    done2 += 1;
  });
  cancelSpeech();
  await sleep(100);
  eq(speech.spoken.length, 1, "chain reset C: a stop inside the settle gap suppresses the pending speak");
  eq(done2, 1, "chain reset C: the caller's settle still lands after the suppressed speak");

  setSpeakTimingForTests({});
  dom.window.close();
}

// ── 验收③（C 切链重置）组件层：paused=true 注入 → resume 后照常出声 ──────────
{
  const scenario = await componentScenario({ gate: false, voices: [{ lang: "zh-CN", name: "Huihui" }] });
  try {
    (scenario.speech.synthRef as Record<string, unknown>).paused = true;
    await clickSpeak();
    ok(scenario.speech.resumeCount() >= 1, "chain reset C: entering the chain resumes a paused-stuck synth");
    eq(scenario.speech.spoken.length >= 1, true, "chain reset C: the read still queues after the resume (sound comes back without restart)");
    ok(resultCard()?.textContent?.includes("Reading aloud") === true, "chain reset C: speaking card is on screen");
    ok(speakButton()?.textContent?.includes("Stop") === true, "chain reset C: toggle flips to Stop");
  } finally {
    await scenario.cleanup();
  }
}

// ── 验收②（B 泄漏修）：mimo 播放中关卡片 → speaking 归零、下次点击=开始 ──────
{
  const scenario = await componentScenario({ gate: true, voices: [{ lang: "zh-CN", name: "Chinese" }] });
  try {
    await clickSpeak();
    eq(scenario.bridge.synthesizeCalls.length, 1, "mimo leak B: the first click rides the mimo transport");
    ok(resultCard() != null, "mimo leak B: the speaking card is open");
    ok(speakButton()?.textContent?.includes("Stop") === true, "mimo leak B: toggle reads Stop while mimo plays");

    // 关卡片（cancel 路径）→ speaking 态必须归零。
    await act(async () => {
      resultCard()?.querySelector<HTMLButtonElement>(".transcript-selection-result-card__close")?.click();
      await flushTimers();
      await flushTimers();
    });
    eq(resultCard(), null, "mimo leak B: the card closes");
    ok(speakButton()?.textContent?.includes("Read aloud") === true, "mimo leak B: speaking lands on close (toggle back to Read aloud)");

    // 下次点击 = 开始朗读（新合成请求发出），而不是判「停止」无所事事。
    await clickSpeak();
    eq(scenario.bridge.synthesizeCalls.length, 2, "mimo leak B: the next click starts a fresh read (new synthesis request)");
    const audio = FakeAudio.instances[FakeAudio.instances.length - 1];
    ok(Boolean(audio) && audio.playCalls === 1, "mimo leak B: the fresh read plays");
    await act(async () => {
      audio.onended?.();
      await flushTimers();
      await flushTimers();
    });
    eq(resultCard(), null, "mimo leak B: the fresh read settles and closes the card");
  } finally {
    await scenario.cleanup();
  }
}

// ── 验收②（B/D mimo 心跳）：长 mimo 播放中 ontimeupdate 在位 → 时间跳变后点击仍是停止 ──
{
  const scenario = await componentScenario({ gate: true, voices: [{ lang: "zh-CN", name: "Chinese" }] });
  try {
    await clickSpeak();
    eq(scenario.bridge.synthesizeCalls.length, 1, "mimo heartbeat: playback starts");
    const audio = FakeAudio.instances[FakeAudio.instances.length - 1];
    const realNow = Date.now;
    Date.now = () => realNow() + (SPEAKING_STALE_MS + 1000);
    // 播放心跳到达：进度戳刷新 → 会话仍是「活的」→ 点击必须还是停止。
    await act(async () => {
      audio.ontimeupdate?.();
      await flushTimers();
    });
    await clickSpeak();
    Date.now = realNow;
    eq(scenario.bridge.synthesizeCalls.length, 1, "mimo heartbeat: a heartbeat-fresh long read still stops (no restart)");
    eq(resultCard(), null, "mimo heartbeat: the stop closes the card");
  } finally {
    await scenario.cleanup();
  }
}

// ── 验收④（D toggle 自愈）：进度停滞 >10s → 点击执行开始而非停止 ─────────────
{
  const scenario = await componentScenario({ gate: false, voices: [{ lang: "zh-CN", name: "Huihui" }] });
  try {
    await clickSpeak();
    eq(scenario.speech.spoken.length, 1, "stale D: the first read queues");
    ok(speakButton()?.textContent?.includes("Stop") === true, "stale D: toggle reads Stop");

    // 注入：引擎自会话开始后再无任何进度，时钟走过 10s。
    const realNow = Date.now;
    Date.now = () => realNow() + (SPEAKING_STALE_MS + 1000);
    await clickSpeak();
    Date.now = realNow;

    eq(scenario.speech.spoken.length, 2, "stale D: the stale click STARTS a fresh read (not a no-op stop)");
    ok(resultCard()?.textContent?.includes("Reading aloud") === true, "stale D: the fresh read shows its own speaking card");
    ok(speakButton()?.textContent?.includes("Stop") === true, "stale D: the fresh session owns the toggle again");
  } finally {
    await scenario.cleanup();
  }
}

// ── 验收④对偶（D 不误杀）：有进度心跳的长读 >10s 后点击仍是停止 ──────────────
{
  const scenario = await componentScenario({ gate: false, voices: [{ lang: "zh-CN", name: "Huihui" }] });
  try {
    await clickSpeak();
    eq(scenario.speech.spoken.length, 1, "stale guard: the read queues");
    const realNow = Date.now;
    Date.now = () => realNow() + (SPEAKING_STALE_MS + 1000);
    // onboundary 心跳到达（合法长读持续发声）→ 进度戳刷新 → 点击必须还是停止。
    await act(async () => {
      scenario.speech.spoken[0]?.onboundary?.();
      await flushTimers();
    });
    await clickSpeak();
    Date.now = realNow;
    eq(scenario.speech.spoken.length, 1, "stale guard: a heartbeat-fresh long read still stops (never restarts)");
    eq(resultCard(), null, "stale guard: the stop closes the card");
    ok(speakButton()?.textContent?.includes("Read aloud") === true, "stale guard: the toggle settles back");
  } finally {
    await scenario.cleanup();
  }
}

// ── 验收④对偶（D 不误杀）：10s 内的正常会话，点击仍是停止（tl1709 语义不漂移）──
{
  const scenario = await componentScenario({ gate: false, voices: [{ lang: "zh-CN", name: "Huihui" }] });
  try {
    await clickSpeak();
    eq(scenario.speech.spoken.length, 1, "fresh stop: the read queues");
    await clickSpeak();
    eq(scenario.speech.spoken.length, 1, "fresh stop: a young session still stops on click (no second utterance)");
    eq(resultCard(), null, "fresh stop: the card closes");
    ok(speakButton()?.textContent?.includes("Read aloud") === true, "fresh stop: the toggle settles back");
  } finally {
    await scenario.cleanup();
  }
}

// ── 双向切换接线钉：开→mimo、关→立即系统链、再开→立即 mimo（点击时现读开关）──
{
  const scenario = await componentScenario({ gate: true, voices: [{ lang: "zh-CN", name: "Chinese" }] });
  try {
    // 开：mimo 声。
    await clickSpeak();
    eq(scenario.bridge.synthesizeCalls.length, 1, "flip on: the read rides mimo");
    eq(scenario.speech.spoken.length, 0, "flip on: the system chain stays idle");
    const audio = FakeAudio.instances[FakeAudio.instances.length - 1];
    await act(async () => {
      audio.onended?.();
      await flushTimers();
      await flushTimers();
    });
    eq(resultCard(), null, "flip on: the mimo read settles");

    // 关（实时翻转开关）：下一次点击立即走系统链。
    await act(async () => {
      setMimoTtsEnabled(false);
      await flushTimers();
    });
    await clickSpeak();
    eq(scenario.speech.spoken.length >= 1, true, "flip off: the very next click reads via the system chain");
    eq(scenario.bridge.synthesizeCalls.length, 1, "flip off: mimo is not touched while the gate is off");
    await act(async () => {
      scenario.speech.endAll();
      await flushTimers();
      await flushTimers();
    });
    eq(resultCard(), null, "flip off: the system read settles");

    // 再开：下一次点击立即回到 mimo。
    await act(async () => {
      setMimoTtsEnabled(true);
      await flushTimers();
    });
    await clickSpeak();
    eq(scenario.bridge.synthesizeCalls.length, 2, "flip on again: the very next click rides mimo");
    eq(scenario.speech.spoken.length, 1, "flip on again: the system chain stays idle");
    await act(async () => {
      FakeAudio.instances[FakeAudio.instances.length - 1].onended?.();
      await flushTimers();
      await flushTimers();
    });
  } finally {
    await scenario.cleanup();
  }
}

// ── gate-off 回归：关态系统链语义不漂移（队列/语音钉/结算一次性）──────────────
{
  const dom = installDom();
  const speech = installSpeechSynthesis([
    { lang: "zh-CN", name: "Huihui" },
    { lang: "en-US", name: "Zira" },
  ]);
  let done = 0;
  speakSegments([
    { text: "用 ", lang: "zh-CN" },
    { text: "git ", lang: "en-US" },
    { text: "提交", lang: "zh-CN" },
  ], () => {
    done += 1;
  });
  eq(speech.spoken.length, 3, "gate off: the tl1815 segment queue is byte-identical (one utterance per segment)");
  eq(speech.spoken[0]?.voice, speech.voices[0], "gate off: zh segment pins the zh voice");
  eq(speech.spoken[1]?.voice, speech.voices[1], "gate off: en segment pins the en voice");
  eq(done, 0, "gate off: settle waits while utterances are pending");
  speech.endAll();
  eq(done, 1, "gate off: natural end settles exactly once");
  dom.window.close();
}

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);

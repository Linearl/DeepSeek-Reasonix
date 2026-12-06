// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2060-speak-state-reset.test.tsx
//
// tl2060：WebView2 系统朗读偶现无声——speak() 被调、onend 正常触发（事件层完整）
// 但无声，重启恢复。根因方向①（speechSynthesis 引擎状态残留）的机制级钉面。
//
// 现象（意见箱 feedback-20261206-082446）：WebView2+speechSynthesis ❌ 无声 /
// WebView2+MiMo audio ✅ / 独立 Chromium+同 speechSynthesis ✅——排除了扬声器、
// 系统 TTS、调用链、voice 缺失；偶现 + 重启恢复 = 状态污染族。
//
// 无声是听觉面，自动化无法断言「有声」。按判例用状态机断言做代理证据：
// 注入污染 → reset 后三态清零 → speak 落进干净引擎（silentAtSpeak=false，
// 即音频流未暂停、队列无残留）→ onstart/onend 路径可达。诚实声明边界：
// 这钉的是「进引擎的状态干净 + 打点在位」，真实发声仍需用户耳朵终验。
//
// 钉面与验收四条对应：
// ① 破坏即红对偶：污染注入（desync/speaking 卡/pending 残留）下，修复前
//    speak 落进脏引擎（silentAtSpeak=true）且 resume 不被调——checkout 基线
//    speech.ts 本文件必须红；修复后同注入 speak 落进干净引擎（绿）。
// ② 入口三态全 reset：cancel + 无条件 resume（不再只认 paused 标志）+
//    busy 引擎延时后复查三态、仍脏则二次 reset。
// ③ 无声现场打点：speak 后 onstartTimeoutMs 内无 onstart → ERROR 级日志
//    （ring+console+desktop.log 三落点）带 speaking/paused/pending/voice
//    快照；paused 读 true 时顺手 resume（暂停引擎不可能在放声，无叠音风险）；
//    打点不结算队列（settle 语义仍归 tl2022 看门狗，独占不双动）。
// ④ tl2022 面回归由其自身套件承接（本文件不改其钉面语义）。

import { JSDOM } from "jsdom";

import { drainFrontendLogRing } from "../lib/frontendLog";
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

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  return dom;
}

// ── speechSynthesis 注入桩（tl2060 状态污染模型）─────────────────────────────
//
// 与 tl2022 桩的关键差异：resume() 同时清 paused 标志与 streamPaused（浏览器侧
// 音频流态）——desync 形态（标志 false、流仍暂停）靠 streamPaused 单独建模；
// speak() 在落队瞬间记录引擎快照（silentAtSpeak / pendingAtSpeak）作为「这发
// 声音进的是干净引擎还是脏引擎」的代理证据。
class FakeUtterance {
  text: string;
  lang = "";
  voice: unknown;
  onstart: (() => void) | null = null;
  onboundary: (() => void) | null = null;
  onend: (() => void) | null = null;
  onerror: (() => void) | null = null;
  // speak() 落队瞬间的引擎快照（代理证据，非 Web API 面）。
  silentAtSpeak = false;
  pendingAtSpeak = false;
  pausedFlagAtSpeak = false;
  constructor(text: string) {
    this.text = text;
  }
}

type InjectOptions = {
  // 首次 cancel 不清引擎态（建模 cancel 与平台 teardown 竞态——返回了但
  // speaking/pending 残留），第二次起恢复正常。
  firstCancelRacesTeardown?: boolean;
  // speak() 时引擎重新闩上 paused（建模运行中重新污染，供打点探针的
  // resume 分支用）。
  relatchPausedOnSpeak?: boolean;
};

function installPollutedSynth(voices: Array<{ lang: string; name: string }>, inject: InjectOptions = {}) {
  const spoken: FakeUtterance[] = [];
  let cancelCount = 0;
  let resumeCount = 0;
  // 浏览器侧音频流态：resume 才能清；cancel 清不掉（desync 模型的核心——
  // tl2022 只认 paused 标志，标志 false 时从不 resume，流就一直暂停着）。
  let streamPaused = true;
  const synth = {
    getVoices: () => voices,
    speak: (utterance: FakeUtterance) => {
      utterance.silentAtSpeak = streamPaused || Boolean(synth.paused);
      utterance.pendingAtSpeak = Boolean(synth.pending);
      utterance.pausedFlagAtSpeak = Boolean(synth.paused);
      if (inject.relatchPausedOnSpeak) synth.paused = true;
      spoken.push(utterance);
    },
    cancel: () => {
      cancelCount += 1;
      if (inject.firstCancelRacesTeardown && cancelCount === 1) {
        // 竞态建模：这次 cancel 返回了，但平台态没动。
        return;
      }
      synth.speaking = false;
      synth.pending = false;
    },
    resume: () => {
      resumeCount += 1;
      synth.paused = false;
      streamPaused = false;
    },
    paused: false,
    speaking: false,
    pending: false,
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
    // 注入面：污染直接写 synth 属性。
    ref: synth as unknown as Record<string, unknown>,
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

console.log("\ntl2060 speak state reset");

// ── 钉① desync 形态：三态标志全 false、浏览器侧音频流仍暂停 → 无条件 resume 兜底 ──
// 这就是现场形态的机制代理：tl2022 C 的 resume 被 `synth.paused` 门住，desync
// 时（标志被上次 cancel 清掉、流没清）永远不 resume → speak 落进静音流。
{
  const dom = installDom();
  const speech = installPollutedSynth([{ lang: "zh-CN", name: "Huihui" }]);

  let done = 0;
  let progress = 0;
  speakSegments([{ text: "desynced stream, flags all clear", lang: "zh-CN" }], () => {
    done += 1;
  }, () => {
    progress += 1;
  });

  ok(speech.resumeCount() >= 1, "desync: the entry reset resumes UNCONDITIONALLY (flags false but stream paused)");
  eq(speech.spoken.length, 1, "desync: the utterance queues");
  eq(speech.spoken[0]?.silentAtSpeak, false, "desync: the utterance lands on a clean audio stream (sound path reachable)");
  eq(done, 0, "desync: settle waits for the lifecycle");
  speech.spoken[0]?.onstart?.();
  ok(progress >= 1, "desync: onstart is reachable after the reset (progress heartbeats)");
  speech.spoken[0]?.onend?.();
  eq(done, 1, "desync: the queue settles on its own end");

  dom.window.close();
  removeSpeechSynthesis();
}

// ── 钉② 全态污染（speaking+pending+paused+desync 流）+ 首 cancel 竞态 → 延时后复查二次 reset ──
{
  const dom = installDom();
  setSpeakTimingForTests({ afterCancelDelayMs: 30, onstartTimeoutMs: 30_000 });
  const speech = installPollutedSynth(
    [{ lang: "zh-CN", name: "Huihui" }],
    { firstCancelRacesTeardown: true },
  );
  speech.ref.speaking = true;
  speech.ref.pending = true;
  speech.ref.paused = true;

  let done = 0;
  speakSegments([{ text: "full pollution, racing cancel", lang: "zh-CN" }], () => {
    done += 1;
  });
  eq(speech.spoken.length, 0, "full pollution: a dirty engine does not speak synchronously");
  await sleep(80);
  ok(speech.cancelCount() >= 2, "full pollution: the after-gap recheck cancels again (first cancel raced, residue survived)");
  ok(speech.resumeCount() >= 2, "full pollution: the after-gap recheck resumes again (all three states re-covered)");
  eq(speech.spoken.length, 1, "full pollution: the fresh queue lands after the double reset");
  eq(speech.spoken[0]?.silentAtSpeak, false, "full pollution: the utterance lands clean (stream unpaused, paused flag clear)");
  eq(speech.spoken[0]?.pendingAtSpeak, false, "full pollution: no pending residue behind the fresh utterance");
  speech.spoken[0]?.onstart?.();
  speech.spoken[0]?.onend?.();
  eq(done, 1, "full pollution: onstart/onend path reachable after the reset");

  setSpeakTimingForTests({});
  dom.window.close();
  removeSpeechSynthesis();
}

// ── 钉③ pending 残留专项：cancel 清了 speaking、pending 幸存 → 复查清零后落队 ──
{
  const dom = installDom();
  setSpeakTimingForTests({ afterCancelDelayMs: 30, onstartTimeoutMs: 30_000 });
  const speech = installPollutedSynth(
    [{ lang: "en-US", name: "Zira" }],
    { firstCancelRacesTeardown: true },
  );
  speech.ref.pending = true;

  let done = 0;
  speakSegments([{ text: "pending residue survived the cancel", lang: "en-US" }], () => {
    done += 1;
  });
  await sleep(80);
  eq(speech.spoken[0]?.pendingAtSpeak, false, "pending residue: the recheck clears the queue before speaking");
  eq(speech.spoken[0]?.silentAtSpeak, false, "pending residue: the utterance lands on a clean engine");
  speech.spoken[0]?.onstart?.();
  speech.spoken[0]?.onend?.();
  eq(done, 1, "pending residue: the lifecycle settles normally");

  setSpeakTimingForTests({});
  dom.window.close();
  removeSpeechSynthesis();
}

// ── 钉④ 无声现场打点：speak 后窗口内无 onstart → ERROR + 三态/voice 快照 ──────
{
  const dom = installDom();
  setSpeakTimingForTests({ onstartTimeoutMs: 40, watchdogBaseMs: 500 });
  const speech = installPollutedSynth([{ lang: "zh-CN", name: "Huihui" }]);

  const consoleErrors: string[] = [];
  const originalConsoleError = console.error;
  console.error = (...parts: unknown[]) => {
    consoleErrors.push(parts.map((part) => String(part)).join(" "));
  };

  drainFrontendLogRing();
  let done = 0;
  speakSegments([{ text: "never starts", lang: "zh-CN" }], () => {
    done += 1;
  });
  eq(speech.spoken.length, 1, "onstart probe: the utterance queues");
  await sleep(90);

  const ring = drainFrontendLogRing();
  const probeLine = ring.find((line) => line.includes("tl2060") && line.includes("onstart"));
  ok(Boolean(probeLine), "onstart probe: the silent read lands an ERROR log within the window");
  ok(
    Boolean(probeLine?.includes("speaking=false") && probeLine?.includes("paused=") && probeLine?.includes("pending=")),
    `onstart probe: the snapshot carries speaking/paused/pending — ${probeLine ?? "(no line)"}`,
  );
  ok(Boolean(probeLine?.includes('voice="Huihui"')), "onstart probe: the snapshot carries the voice name");
  eq(consoleErrors.length >= 1, true, "onstart probe: the log rides console.error (level=ERROR face)");
  eq(done, 0, "onstart probe: telemetry does NOT settle the queue (the tl2022 watchdog still owns settle)");
  await sleep(550);
  eq(done, 1, "onstart probe: the watchdog settles afterwards, unchanged");

  console.error = originalConsoleError;
  setSpeakTimingForTests({});
  dom.window.close();
  removeSpeechSynthesis();
}

// ── 钉⑤ 打点的 paused 分支：探针窗口内 paused 读 true → 顺手 resume（快照注明）──
{
  const dom = installDom();
  setSpeakTimingForTests({ onstartTimeoutMs: 40, watchdogBaseMs: 500 });
  const speech = installPollutedSynth(
    [{ lang: "zh-CN", name: "Huihui" }],
    { relatchPausedOnSpeak: true },
  );

  drainFrontendLogRing();
  const resumesBeforeProbe = speech.resumeCount();
  let done = 0;
  speakSegments([{ text: "paused re-latched mid-session", lang: "zh-CN" }], () => {
    done += 1;
  });
  await sleep(90);
  ok(speech.resumeCount() > resumesBeforeProbe, "onstart probe: a paused-stuck synth at probe time is resumed on the spot");
  const ring = drainFrontendLogRing();
  const probeLine = ring.find((line) => line.includes("tl2060"));
  ok(Boolean(probeLine?.includes("resumed-paused-synth")), "onstart probe: the snapshot records the in-place resume");
  await sleep(550);
  eq(done, 1, "onstart probe: settle semantics untouched (watchdog settles)");

  setSpeakTimingForTests({});
  dom.window.close();
  removeSpeechSynthesis();
}

// ── 钉⑥ 干净引擎不误报：正常 onstart 到达 → 无打点、无多余 reset ─────────────
{
  const dom = installDom();
  setSpeakTimingForTests({ onstartTimeoutMs: 40, watchdogBaseMs: 500 });
  const speech = installPollutedSynth([{ lang: "zh-CN", name: "Huihui" }]);
  // 干净引擎：desync 桩默认 streamPaused=true，先 resume 一次模拟健康态。
  speech.ref.paused = false;

  drainFrontendLogRing();
  const resumesAtEntry = speech.resumeCount();
  let done = 0;
  speakSegments([{ text: "healthy engine", lang: "zh-CN" }], () => {
    done += 1;
  });
  speech.spoken[0]?.onstart?.();
  await sleep(90);
  eq(drainFrontendLogRing().length, 0, "healthy engine: no silence log when onstart arrives");
  eq(speech.resumeCount(), resumesAtEntry + 1, "healthy engine: exactly the one entry resume, no probe-time churn");
  speech.spoken[0]?.onend?.();
  eq(done, 1, "healthy engine: settles normally");

  setSpeakTimingForTests({});
  dom.window.close();
  removeSpeechSynthesis();
}

// ── 钉⑦ stop-after-queue 仍立（tl2022 C epoch 语义不漂移）：settle 窗口内 stop → 不出声 ──
{
  const dom = installDom();
  setSpeakTimingForTests({ afterCancelDelayMs: 30, onstartTimeoutMs: 30_000 });
  // 首 cancel 竞态建模（speaking 残留）→ engineBusy=true → 延时窗口路径激活，
  // 与 tl2022 C 的「延时窗口内 stop」场景同构。
  const speech = installPollutedSynth(
    [{ lang: "zh-CN", name: "Huihui" }],
    { firstCancelRacesTeardown: true },
  );
  speech.ref.speaking = true;

  drainFrontendLogRing();
  let done = 0;
  speakSegments([{ text: "stopped inside the gap", lang: "zh-CN" }], () => {
    done += 1;
  });
  cancelSpeech();
  await sleep(80);
  eq(speech.spoken.length, 0, "epoch: a stop inside the settle gap still suppresses the fresh queue");
  eq(done, 1, "epoch: the caller still settles");
  eq(drainFrontendLogRing().length, 0, "epoch: the suppressed queue leaves no silence log (probe never armed)");

  setSpeakTimingForTests({});
  dom.window.close();
  removeSpeechSynthesis();
}

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);

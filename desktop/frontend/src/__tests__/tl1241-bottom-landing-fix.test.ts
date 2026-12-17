// Run: tsx src/__tests__/tl1241-bottom-landing-fix.test.ts
//
// tl 1241 — 贴底随机失效的漏判A最小修（kernel 层验收面）。
//
// 病灶（tl1219 报告 §1）：atBottomValue 是三条件门控的条件快照
// （手势 + 非 writeTop + 有位移，transcriptKernel.observeNativeScroll），
// programmatic 贴底写入（跳底按钮 / tail-follow）全部被门控早退吃掉，
// 切走时刻 bottomBySession 记下陈旧值；tl1204 删掉无条件贴底兜底后，
// restoreLanding 由 anchor 快照单点裁决 → 快照失真即随机不贴底。
//
// 修法（协调线 07:1x 派单，最小档）：restoreLanding 增加实测视口入参——
// 实测贴底则显式归 tail（「当前确实贴底」作为当前证据，取代陈旧快照）。
// 红线：实测不贴底（reader 停中部）绝不归 tail——1196 形态 2/3 的
// reader 驻留保护原样保留；不传实测时行为与修复前逐字节一致。
//
// tl2287 R2（20261217 用户实测证伪后拍板）：上述实测降级在切回路径被证伪——
// 切面时刻的「实测贴底」是出向 surface 的遗留 scrollTop（遗留值超入向
// extent 时被浏览器钳到入向底），不是目标 tab 的阅读位。降级由此变成
// 「未贴底 tab 切过去也自动贴底」（包158 返修1053），且把读者存储锚覆盖成
// tail（此后每次切回都拉底）。R2 语义=tab 滚动位置按 tab 记忆恢复：
// restoreLanding 的实测入参整体删除，block 锚即权威；tl1241 想修的
// stale-verdict 场景经锚自愈（programmatic 跳底写 anchor=tail；内容收缩由
// 浏览器钳制自然落底）。切面伪影形态的破坏即红钉在 hook 层
// tl2287-tab-switch-instant-landing.test.tsx P8。

import {
  TranscriptKernel,
  type TranscriptKernelClock,
  type TranscriptViewportSnapshot,
  type TranscriptWriteRequest,
  type TranscriptWriteResult,
} from "../lib/transcriptKernel";

let passed = 0;
let failed = 0;
function ok(condition: unknown, label: string) {
  if (condition) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const good = actual === expected;
  ok(good, good ? label : `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

function snapshot(scrollTop: number, scrollHeight = 1000, clientHeight = 500): TranscriptViewportSnapshot {
  return {
    scrollTop,
    scrollHeight,
    clientHeight,
    visibleBlocks: [
      { key: "blk-early", top: 0, bottom: 200 },
      { key: "blk-mid", top: 200, bottom: 600 },
      { key: "blk-tail", top: 600, bottom: 1000 },
    ],
  };
}

function manualClock() {
  const frames: Array<() => void> = [];
  const clock: TranscriptKernelClock = {
    now: () => 0,
    requestAnimationFrame: (callback) => { frames.push(callback); return frames.length; },
    cancelAnimationFrame: () => {},
    setTimeout: () => 0 as unknown as ReturnType<typeof setTimeout>,
    clearTimeout: () => {},
  };
  return { clock, frames, flushOne: () => { const callback = frames.shift(); callback?.(); } };
}

type WriteLog = { request: TranscriptWriteRequest; result: TranscriptWriteResult };
function kernelWithWriter(
  clock: TranscriptKernelClock,
  respond: (request: TranscriptWriteRequest) => TranscriptWriteResult,
): { kernel: TranscriptKernel; writes: WriteLog[] } {
  const writes: WriteLog[] = [];
  const kernel = new TranscriptKernel({ clock, emit: () => {} });
  kernel.connectWriter((request) => {
    const result = respond(request);
    writes.push({ request, result });
    return result;
  });
  return { kernel, writes };
}

const acceptAll = (request: TranscriptWriteRequest): TranscriptWriteResult => ({
  accepted: true,
  offset: Number.isFinite(request.offset) ? request.offset : 800,
  changed: true,
});

/** 失真态构造：会话 A 的 kernel 快照 = atBottomValue=false + anchor=block
 * （合法 reader 停中部），切走写入 bottomBySession=false。 */
function parkReaderMidTranscript(kernel: TranscriptKernel): void {
  kernel.beginUserGesture(snapshot(300));
  kernel.observeNativeScroll(snapshot(300)); // 1000-500-300=200 > 4 → reader
  kernel.endUserGesture();
}

process.stdout.write("\n[tl 1241] bottom-landing stale-snapshot fix (kernel layer)\n");

// --- S4: 漏判A本体读数——跳底按钮（programmatic）后条件快照仍陈旧 false。
// 这就是 atBottomValue 与实测可背离的证据（打点①的价值佐证）。 ---
{
  const { clock } = manualClock();
  const { kernel } = kernelWithWriter(clock, acceptAll);
  kernel.replaceSurface("A");
  parkReaderMidTranscript(kernel);
  eq(kernel.atBottom, false, "S4: reader park reads atBottom=false");
  kernel.scrollToTail(); // jump-to-bottom button path (programmatic write)
  eq(kernel.anchor.kind, "tail", "S4: the jump flips the anchor to tail");
  eq(kernel.atBottom, false,
    "S4: the conditional snapshot stays stale-false after the programmatic bottom write (leak A, unchanged by design)");
}

// --- E: 只读三元组 getter（打点①的 kernel 侧出口）。 ---
{
  const { clock } = manualClock();
  const { kernel } = kernelWithWriter(clock, acceptAll);
  eq(kernel.surface, "", "E: fresh kernel reports an empty surface");
  kernel.replaceSurface("A");
  eq(kernel.surface, "A", "E: surface getter reports the active session");
  eq(kernel.peekBottomSnapshot("A"), undefined, "E: no bottom snapshot before any switch-away");
  parkReaderMidTranscript(kernel);
  kernel.replaceSurface("B");
  eq(kernel.peekBottomSnapshot("A"), false, "E: switch-away recorded the stale verdict for A");
  eq(kernel.peekBottomSnapshot("B"), undefined, "E: B has no snapshot yet");
}

// --- S2: tl2287 R2 反转点——切回时快照失真（anchor=block），即便容器实测
// 贴底（切面遗留 scrollTop/钳制伪影形态）也绝不归 tail：tab 自身记忆赢，
// block 锚原位恢复。实测入参已随 demotion 删除（见文件头 R2 段）；伪影
// 形态（viewport 实测=底）的破坏即红钉在 hook 层 tl2287 P8。 ---
{
  const { clock } = manualClock();
  const { kernel, writes } = kernelWithWriter(clock, acceptAll);
  kernel.replaceSurface("A");
  parkReaderMidTranscript(kernel);
  kernel.replaceSurface("B"); // switch away: bottomBySession(A)=false, anchors(A)=block
  kernel.replaceSurface("A"); // switch back: else branch restores the stale block anchor
  eq(kernel.anchor.kind, "block", "S2: the stale block anchor is what the authority holds");

  const writesBefore = writes.length;
  // 旧 S2 在此处传实测贴底三元组触发降级归 tail；R2 后无实测入参，
  // 恢复协议只认 tab 自身锚位记忆。
  const landed = kernel.restoreLanding((key) => (key === "blk-mid" ? 200 : undefined));
  eq(landed, true, "S2: the reader restore lands synchronously via its block anchor");
  eq(kernel.anchor.kind, "block", "S2: the anchor stays block (no tail demotion on switch-back)");
  eq(kernel.intent, "reader", "S2: the reader intent is preserved");
  eq(kernel.atBottom, false, "S2: the verdict stays truthful (reader, not at bottom)");
  eq(writes.some((write) => write.request.owner === "tail-follow" && write.result.accepted),
    false, "S2: no tail write exists on the switch-back restore path");
  const blockWrite = writes.slice(writesBefore).find((write) => write.request.owner === "restore");
  eq(blockWrite?.request.offset, 300, "S2: the block restore re-applied the reader position (300)");
}

// --- S2b（红线）: 同一失真态 + 实测不贴底（reader 停中部）→ 绝不归 tail，
// block 落位原样保留（1196 形态 2/3 的 reader 驻留保护）。 ---
{
  const { clock } = manualClock();
  const { kernel, writes } = kernelWithWriter(clock, acceptAll);
  kernel.replaceSurface("A");
  parkReaderMidTranscript(kernel);
  kernel.replaceSurface("B");
  kernel.replaceSurface("A");

  const writesBefore = writes.length;
  // blk-mid top=200, capture offset=300-200=100 → the restore re-applies 300.
  const landed = kernel.restoreLanding((key) => (key === "blk-mid" ? 200 : undefined));
  eq(landed, true, "S2b: the reader restore still lands via its block anchor");
  eq(kernel.anchor.kind, "block", "S2b: NOT at the bottom measured -> the anchor stays block (no tail force)");
  eq(kernel.intent, "reader", "S2b: the reader intent is untouched");
  ok(!writes.slice(writesBefore).some((write) => write.request.owner === "tail-follow"),
    "S2b: no tail write exists on the measured-mid restore path");
  const blockWrite = writes.slice(writesBefore).find((write) => write.request.owner === "restore");
  eq(blockWrite?.request.offset, 300, "S2b: the block restore re-applied the reader position");
}

// --- S2c: 不传实测入参 = 行为与修复前一致（opt-in 门控，非无条件贴底）。 ---
{
  const { clock } = manualClock();
  const { kernel, writes } = kernelWithWriter(clock, acceptAll);
  kernel.replaceSurface("A");
  parkReaderMidTranscript(kernel);
  kernel.replaceSurface("B");
  kernel.replaceSurface("A");

  const writesBefore = writes.length;
  const landed = kernel.restoreLanding((key) => (key === "blk-mid" ? 200 : undefined));
  eq(landed, true, "S2c: without a measurement the block restore still runs");
  eq(kernel.anchor.kind, "block", "S2c: no measurement -> no tail demotion (pre-fix behavior byte-identical)");
  const blockWrite = writes.slice(writesBefore).find((write) => write.request.owner === "restore");
  eq(blockWrite?.request.offset, 300, "S2c: the block landing position is unchanged");
}

// --- S3: 多轮切走切回贴底稳定（bottomBySession 贴底记忆逐轮生效；R2 后
// 恢复协议无实测入参，贴底 tab 原位=底由 replaceSurface 的 tail restore
// 承载）。 ---
{
  const { clock } = manualClock();
  const { kernel } = kernelWithWriter(clock, acceptAll);
  kernel.replaceSurface("A");
  for (let round = 1; round <= 3; round += 1) {
    // A 用户坐在底部（实测贴底的位置）
    kernel.beginUserGesture(snapshot(500));
    kernel.observeNativeScroll(snapshot(500)); // 1000-500-500=0 → tail
    kernel.endUserGesture();
    eq(kernel.anchor.kind, "tail", `S3 r${round}: A parked at the bottom owns the tail`);

    kernel.replaceSurface("B"); // switch away
    // B 的生命周期里 kernel 快照被 B 的内容改写（模拟任意失真源）
    parkReaderMidTranscript(kernel);
    kernel.replaceSurface("A"); // switch back

    const landed = kernel.restoreLanding();
    eq(landed, true, `S3 r${round}: switch-back lands synchronously`);
    eq(kernel.anchor.kind, "tail", `S3 r${round}: switch-back verdict is tail (stability across rounds)`);
  }
}

process.stdout.write(`\n[tl 1241 kernel] passed=${passed} failed=${failed}\n`);
if (failed > 0) process.exit(1);

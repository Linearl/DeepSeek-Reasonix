// Run: tsx src/__tests__/remote-store.test.ts
//
// Tests for the remote store's status/fingerprint reconciliation and the
// bridge mock's remote:* event fan-out.

import { RemoteConnectionTimeoutError, useRemoteStore, waitForRemoteConnection, connectAndAwaitRemoteHost } from "../store/remote";
import { onRemoteStatus, __emitMockRemote } from "../lib/bridge";
import { isRemoteHostKeyMismatch, remoteConnectionErrorSummaryKey } from "../lib/remoteErrors";
import type { RemoteConnectionStatus } from "../lib/types";

let passed = 0;
let failed = 0;

function eq(a: unknown, b: unknown, label: string) {
  if (JSON.stringify(a) === JSON.stringify(b)) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}\n`);
    failed += 1;
  }
}

function reset() {
  useRemoteStore.setState({ hosts: [], statuses: {}, pendingFingerprint: null, pendingSecretPrompt: null, statusPopoverRequest: null });
}

useRemoteStore.getState().setHosts([
  { id: "box", label: "box", host: "box.test", port: 22, user: "dev", identityFile: "", proxyJump: "", defaultWorkspace: "/srv/app", serveInstall: "auto", credentialMode: "remote", useSSHConfig: false },
]);
eq(useRemoteStore.getState().hosts[0]?.defaultWorkspace, "/srv/app", "configured hosts hydrate persistent UI state");

// pending_hostkey status sets the pending fingerprint that drives the dialog.
reset();
useRemoteStore.getState().applyStatus({
  hostId: "box",
  state: "pending_hostkey",
  fingerprint: { hostId: "box", address: "1.2.3.4:22", keyType: "ssh-ed25519", sha256: "AAAA" },
});
eq(useRemoteStore.getState().pendingFingerprint?.sha256, "AAAA", "pending_hostkey sets fingerprint");

// A stale dialog completion must not clear a newer fingerprint.
const oldFingerprint = useRemoteStore.getState().pendingFingerprint!;
useRemoteStore.getState().applyStatus({
  hostId: "other",
  state: "pending_hostkey",
  fingerprint: { hostId: "other", address: "2.3.4.5:22", keyType: "ssh-ed25519", sha256: "BBBB" },
});
useRemoteStore.getState().clearPendingFingerprint(oldFingerprint);
eq(useRemoteStore.getState().pendingFingerprint?.sha256, "BBBB", "stale dialog cannot clear newer fingerprint");

// A subsequent non-pending status for the same host clears the fingerprint.
useRemoteStore.getState().applyStatus({ hostId: "other", state: "connected" });
eq(useRemoteStore.getState().pendingFingerprint, null, "resolution clears fingerprint");
eq(useRemoteStore.getState().statuses["other"]?.state, "connected", "status recorded");

// Interactive credentials expose metadata to the UI, never the secret value.
reset();
useRemoteStore.getState().applyStatus({
  hostId: "box",
  state: "pending_secret",
  secretPrompt: { promptId: "prompt-1", hostId: "box", host: "dev@box.test", kind: "password" },
});
eq(useRemoteStore.getState().pendingSecretPrompt?.kind, "password", "pending_secret opens the one-shot credential dialog");
eq(JSON.stringify(useRemoteStore.getState().statuses.box).includes("secret-value"), false, "status contains no credential plaintext");
const oldSecretPrompt = useRemoteStore.getState().pendingSecretPrompt!;
useRemoteStore.getState().applyStatus({
  hostId: "other",
  state: "pending_secret",
  secretPrompt: { promptId: "prompt-2", hostId: "other", host: "other.test", kind: "passphrase" },
});
useRemoteStore.getState().clearPendingSecretPrompt(oldSecretPrompt);
eq(useRemoteStore.getState().pendingSecretPrompt?.hostId, "other", "stale credential dialog cannot clear a newer prompt");
const firstIdentityPrompt = {
  promptId: "prompt-3", hostId: "other", host: "other.test", kind: "passphrase" as const, identity: "id_first",
};
useRemoteStore.getState().applyStatus({ hostId: "other", state: "pending_secret", secretPrompt: firstIdentityPrompt });
useRemoteStore.getState().applyStatus({
  hostId: "other",
  state: "pending_secret",
  secretPrompt: { promptId: "prompt-4", hostId: "other", host: "other.test", kind: "passphrase", identity: "id_second" },
});
useRemoteStore.getState().clearPendingSecretPrompt(firstIdentityPrompt);
eq(useRemoteStore.getState().pendingSecretPrompt?.identity, "id_second", "one key prompt cannot clear the next key prompt");
const oldSameMetadataPrompt = useRemoteStore.getState().pendingSecretPrompt!;
useRemoteStore.getState().applyStatus({
  hostId: "other",
  state: "pending_secret",
  secretPrompt: { promptId: "prompt-5", hostId: "other", host: "other.test", kind: "passphrase", identity: "id_second" },
});
useRemoteStore.getState().clearPendingSecretPrompt(oldSameMetadataPrompt);
eq(useRemoteStore.getState().pendingSecretPrompt?.promptId, "prompt-5", "opaque prompt ID protects sequential prompts with identical metadata");
useRemoteStore.getState().applyStatus({ hostId: "other", state: "connecting" });
eq(useRemoteStore.getState().pendingSecretPrompt, null, "credential resolution clears the prompt");

// setStatuses replaces the whole map (mount hydration).
useRemoteStore.getState().setStatuses([
  { hostId: "a", state: "connected" },
  { hostId: "b", state: "reconnecting", attempt: 2 },
]);
eq(Object.keys(useRemoteStore.getState().statuses).sort(), ["a", "b"], "setStatuses hydrates");
eq(useRemoteStore.getState().statuses["b"]?.attempt, 2, "attempt preserved");

// Late hydration fills missing hosts without overwriting a newer live event.
useRemoteStore.getState().applyStatus({ hostId: "live", state: "connected" });
useRemoteStore.getState().hydrateStatuses([
  { hostId: "live", state: "connecting" },
  { hostId: "snapshot-only", state: "connected" },
]);
eq(useRemoteStore.getState().statuses["live"]?.state, "connected", "hydration preserves newer live status");
eq(useRemoteStore.getState().statuses["snapshot-only"]?.state, "connected", "hydration fills missing status");

useRemoteStore.getState().requestStatusPopover("box");
const firstReveal = useRemoteStore.getState().statusPopoverRequest!;
eq(firstReveal.hostId, "box", "connection failures can request the anchored status popover");
useRemoteStore.getState().requestStatusPopover("box");
const secondReveal = useRemoteStore.getState().statusPopoverRequest!;
eq(secondReveal.nonce > firstReveal.nonce, true, "repeated failures create a fresh popover request");
useRemoteStore.getState().clearStatusPopoverRequest(firstReveal);
eq(useRemoteStore.getState().statusPopoverRequest?.nonce, secondReveal.nonce, "stale popover completion cannot clear a newer request");
useRemoteStore.getState().clearStatusPopoverRequest(secondReveal);
eq(useRemoteStore.getState().statusPopoverRequest, null, "matching popover request is consumed");

const mismatchStatus: RemoteConnectionStatus = {
  hostId: "box",
  state: "stopped",
  error: "raw path-bearing backend error",
  errorDetails: {
    code: "host_key_mismatch",
    presentedSha256: "SHA256:new",
    knownHostRecords: [{ path: "/home/dev/.ssh/known_hosts", line: 7 }],
  },
};
eq(isRemoteHostKeyMismatch(mismatchStatus), true, "structured mismatch is recognized without parsing raw error text");
eq(remoteConnectionErrorSummaryKey(mismatchStatus), "remote.error.summary.host_key_mismatch", "mismatch uses the localized safe summary");
eq(
  remoteConnectionErrorSummaryKey({ hostId: "legacy", state: "degraded", error: "forward attach failed" }),
  "remote.error.summary.degraded",
  "legacy degraded status falls back to the warning summary",
);

const connectionReady = waitForRemoteConnection("waiting", 1_000);
useRemoteStore.getState().applyStatus({ hostId: "waiting", state: "connected" });
await connectionReady;
eq(useRemoteStore.getState().statuses["waiting"]?.state, "connected", "connection waiter resolves on live connected status");

useRemoteStore.getState().applyStatus({ hostId: "failed", state: "stopped", error: "handshake failed" });
let failedConnection = "";
try {
  await waitForRemoteConnection("failed", 1_000);
} catch (err) {
  failedConnection = err instanceof Error ? err.message : String(err);
}
eq(failedConnection, "handshake failed", "connection waiter rejects the host error without waiting for timeout");

useRemoteStore.getState().applyStatus({ hostId: "timeout", state: "connecting" });
let timeoutError: unknown;
try {
  await waitForRemoteConnection("timeout", 1);
} catch (err) {
  timeoutError = err;
}
eq(timeoutError instanceof RemoteConnectionTimeoutError, true, "connection waiter exposes a typed timeout for recovery UI");
eq(useRemoteStore.getState().statuses.timeout?.state, "connecting", "connection timeout does not forge a backend terminal state");

// The bridge mock fan-out delivers remote:status to subscribers.
(function testMockFanout() {
  if (typeof window === "undefined") {
    (globalThis as Record<string, unknown>).window = {} as Window & typeof globalThis;
  }
  let received: RemoteConnectionStatus | null = null;
  const off = onRemoteStatus((s) => {
    received = s;
  });
  __emitMockRemote("status", { hostId: "z", state: "connected" });
  eq(received !== null && (received as RemoteConnectionStatus).hostId, "z", "mock fan-out delivers status");
  off();
  received = null;
  __emitMockRemote("status", { hostId: "y", state: "connected" });
  eq(received, null, "unsubscribe stops delivery");
})();

// setServer keys per-workspace entries under the host; one workspace's events
// never overwrite another's.
(function testPerWorkspaceServers() {
  const set = useRemoteStore.getState().setServer;
  set({ hostId: "box", workspace: "/srv/app", state: "ready" });
  set({ hostId: "box", workspace: "/srv/web", state: "starting" });
  const servers = useRemoteStore.getState().servers;
  eq(servers.box?.["/srv/app"]?.state, "ready", "first workspace keeps its entry");
  eq(servers.box?.["/srv/web"]?.state, "starting", "second workspace gets its own entry");
  set({ hostId: "box", workspace: "/srv/web", state: "ready" });
  eq(useRemoteStore.getState().servers.box?.["/srv/app"]?.state, "ready", "updating one workspace leaves the other untouched");
  eq(useRemoteStore.getState().servers.box?.["/srv/web"]?.state, "ready", "updated workspace reflects the new state");
})();

// ── tl2361 D1：统一一次连接的准备、发起、等待（内存重放，不触真实 SSH）──
const sleep = (ms: number) => new Promise<void>((res) => setTimeout(res, ms));

// 旧失败 → 先返回 → 新成功；两种到达顺序各 3 次。
for (let round = 0; round < 3; round++) {
  reset();
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  const p = connectAndAwaitRemoteHost("box", () => sleep(15), { timeoutMs: 2_000 });
  // 新状态稍后到达（launch 已先返回）
  setTimeout(() => {
    useRemoteStore.getState().applyStatus({ hostId: "box", state: "connecting" });
    useRemoteStore.getState().applyStatus({ hostId: "box", state: "connected" });
  }, 30);
  await p;
  eq(useRemoteStore.getState().statuses.box?.state, "connected", `stale failure + late launch + fresh success keeps the fresh result (order A, round ${round})`);
}
for (let round = 0; round < 3; round++) {
  reset();
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  const p = connectAndAwaitRemoteHost("box", () => sleep(60), { timeoutMs: 5_000 });
  // 新状态先于 launch 返回到达：等待必须先读现状
  setTimeout(() => {
    useRemoteStore.getState().applyStatus({ hostId: "box", state: "connecting" });
    useRemoteStore.getState().applyStatus({ hostId: "box", state: "connected" });
  }, 15);
  await p;
  eq(useRemoteStore.getState().statuses.box?.state, "connected", `event-before-launch order still reads the fresh result (order B, round ${round})`);
}

// 旧失败 → 先返回 → 新失败；只保留新错误，两种到达顺序各 3 次。
for (let round = 0; round < 3; round++) {
  reset();
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  const p = connectAndAwaitRemoteHost("box", () => sleep(15), { timeoutMs: 2_000 });
  setTimeout(() => {
    useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "fresh failure" });
  }, 30);
  let caught: unknown;
  try {
    await p;
  } catch (err) {
    caught = err;
  }
  eq(caught instanceof Error && (caught as Error).message, "fresh failure", `stale failure + late launch + fresh failure propagates only the fresh error (order A, round ${round})`);
  eq(useRemoteStore.getState().statuses.box?.error, "fresh failure", `store keeps the fresh error (order A, round ${round})`);
}
for (let round = 0; round < 3; round++) {
  reset();
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  const p = connectAndAwaitRemoteHost("box", () => sleep(60), { timeoutMs: 5_000 });
  setTimeout(() => {
    useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "fresh failure" });
  }, 15);
  let caught: unknown;
  try {
    await p;
  } catch (err) {
    caught = err;
  }
  eq(caught instanceof Error && (caught as Error).message, "fresh failure", `event-before-launch failure order propagates only the fresh error (order B, round ${round})`);
}

// 已有 pending_secret：不写入、不重发、不让旧错提前结束（超时必须是等待超时）。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  useRemoteStore.getState().applyStatus({
    hostId: "box",
    state: "pending_secret",
    secretPrompt: { promptId: "prompt-tl2361", hostId: "box", host: "dev@box.test", kind: "password" },
  });
  let launched = false;
  let caught: unknown;
  try {
    await connectAndAwaitRemoteHost("box", () => {
      launched = true;
      return Promise.resolve();
    }, { timeoutMs: 30 });
  } catch (err) {
    caught = err;
  }
  eq(launched, false, "pending secret prompt suppresses the relaunch");
  eq(useRemoteStore.getState().pendingSecretPrompt?.promptId, "prompt-tl2361", "credential prompt survives the connect attempt");
  eq(caught instanceof RemoteConnectionTimeoutError, true, "old error does not end the attempt early while the prompt waits");
}

// 已有 pending_hostkey：同上，提示保留且不重发。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  useRemoteStore.getState().applyStatus({
    hostId: "box",
    state: "pending_hostkey",
    fingerprint: { hostId: "box", address: "1.2.3.4:22", keyType: "ssh-ed25519", sha256: "KEY1" },
  });
  let launched = false;
  try {
    await connectAndAwaitRemoteHost("box", () => {
      launched = true;
      return Promise.resolve();
    }, { timeoutMs: 30 });
  } catch {
    // 等待超时即符合预期
  }
  eq(launched, false, "pending hostkey prompt suppresses the relaunch");
  eq(useRemoteStore.getState().pendingFingerprint?.sha256, "KEY1", "hostkey prompt survives the connect attempt");
}

// 发起直接拒绝（无状态事件）：传出真实错误，临时对象按引用回滚到旧对象。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  const prior = useRemoteStore.getState().statuses.box;
  let caught: unknown;
  try {
    await connectAndAwaitRemoteHost("box", () => Promise.reject(new Error("dial refused")), { timeoutMs: 2_000 });
  } catch (err) {
    caught = err;
  }
  eq(caught instanceof Error && (caught as Error).message, "dial refused", "direct launch rejection propagates the real error");
  eq(useRemoteStore.getState().statuses.box, prior, "temporary connecting object rolls back to the kept prior object");
}

// 发起拒绝但真实事件已到：不回滚，保留后到事件。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  const p = connectAndAwaitRemoteHost("box", () => sleep(40).then(() => {
    throw new Error("dial refused");
  }), { timeoutMs: 5_000 });
  setTimeout(() => useRemoteStore.getState().applyStatus({ hostId: "box", state: "connecting" }), 10);
  let caught: unknown;
  try {
    await p;
  } catch (err) {
    caught = err;
  }
  eq(caught instanceof Error && (caught as Error).message, "dial refused", "rejection with an already-arrived event still propagates");
  eq(useRemoteStore.getState().statuses.box?.state, "connecting", "a genuinely newer event is kept, not rolled back");
}

// 等待超时：清理临时状态（无旧对象则删键），释放后可重试成功。
reset();
{
  let caught: unknown;
  try {
    await connectAndAwaitRemoteHost("box", () => sleep(200), { timeoutMs: 20 });
  } catch (err) {
    caught = err;
  }
  eq(caught instanceof RemoteConnectionTimeoutError, true, "wait timeout is typed");
  eq(useRemoteStore.getState().statuses.box, undefined, "timeout rolls the temporary object back (no prior → key removed)");
  const retry = connectAndAwaitRemoteHost("box", () => sleep(5), { timeoutMs: 2_000 });
  setTimeout(() => useRemoteStore.getState().applyStatus({ hostId: "box", state: "connected" }), 20);
  await retry;
  eq(useRemoteStore.getState().statuses.box?.state, "connected", "a fresh round launches after the in-flight release");
}

// degraded 直接走后续，不发起。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "degraded" });
  let launched = false;
  await connectAndAwaitRemoteHost("box", () => {
    launched = true;
    return Promise.resolve();
  });
  eq(launched, false, "degraded skips the launch");
}

// 同主机双击只触发一次发起；释放后新一轮正常。
reset();
{
  let launches = 0;
  const first = connectAndAwaitRemoteHost("box", () => {
    launches += 1;
    return sleep(40);
  }, { timeoutMs: 5_000 });
  const second = connectAndAwaitRemoteHost("box", () => {
    launches += 1;
    return sleep(40);
  }, { timeoutMs: 5_000 });
  setTimeout(() => useRemoteStore.getState().applyStatus({ hostId: "box", state: "connected" }), 60);
  await Promise.all([first, second]);
  eq(launches, 1, "adjacent double click triggers one launch");
  // 上一轮已 connected：共用函数按表格直接走后续、不重发。
  await connectAndAwaitRemoteHost("box", () => {
    launches += 1;
    return sleep(5);
  }, { timeoutMs: 2_000 });
  eq(launches, 1, "connected state skips a further launch");
  // 清掉状态后验证 in-flight 已释放：新一轮能正常发起（若未释放会复用旧 Promise，launches 停在 1）。
  useRemoteStore.setState((st) => {
    const statuses = { ...st.statuses };
    delete statuses.box;
    return { statuses };
  });
  const third = connectAndAwaitRemoteHost("box", () => {
    launches += 1;
    return sleep(5);
  }, { timeoutMs: 2_000 });
  setTimeout(() => useRemoteStore.getState().applyStatus({ hostId: "box", state: "connected" }), 50);
  await third;
  eq(launches, 2, "settled attempt releases and the next round launches");
}

// 两主机并行互不影响。
reset();
{
  const a = connectAndAwaitRemoteHost("host-a", () => sleep(5), { timeoutMs: 2_000 });
  const b = connectAndAwaitRemoteHost("host-b", () => sleep(5), { timeoutMs: 2_000 });
  setTimeout(() => {
    useRemoteStore.getState().applyStatus({ hostId: "host-a", state: "connected" });
    useRemoteStore.getState().applyStatus({ hostId: "host-b", state: "stopped", error: "host-b failed" });
  }, 20);
  let bErr: unknown;
  try {
    await Promise.all([a, b]);
  } catch (err) {
    bErr = err;
  }
  eq(bErr instanceof Error && (bErr as Error).message, "host-b failed", "parallel hosts keep their own outcomes");
  eq(useRemoteStore.getState().statuses["host-a"]?.state, "connected", "host a success untouched by host b failure");
}

// 新事件同为 connecting：继续等待，不被临时对象回滚误伤。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  const p = connectAndAwaitRemoteHost("box", () => sleep(10), { timeoutMs: 5_000 });
  setTimeout(() => useRemoteStore.getState().applyStatus({ hostId: "box", state: "connecting" }), 25);
  setTimeout(() => useRemoteStore.getState().applyStatus({ hostId: "box", state: "connected" }), 50);
  await p;
  eq(useRemoteStore.getState().statuses.box?.state, "connected", "a fresh connecting event keeps the wait alive until the terminal state");
}

// 无错 stopped 不判失败：正常发起并等待成功。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped" });
  const p = connectAndAwaitRemoteHost("box", () => sleep(5), { timeoutMs: 2_000 });
  setTimeout(() => useRemoteStore.getState().applyStatus({ hostId: "box", state: "connected" }), 20);
  await p;
  eq(useRemoteStore.getState().statuses.box?.state, "connected", "a stop without error is not a failure");
}

// ── tl2361 破坏对照：三个变体应分别触发对应红证 ──
// 对照1（撤掉旧错处理 = 旧入口逻辑）：旧错用例应红。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  const broken = (async () => {
    await sleep(15);
    await waitForRemoteConnection("box", 2_000);
  })();
  setTimeout(() => {
    useRemoteStore.getState().applyStatus({ hostId: "box", state: "connecting" });
    useRemoteStore.getState().applyStatus({ hostId: "box", state: "connected" });
  }, 30);
  let caught: unknown;
  try {
    await broken;
  } catch (err) {
    caught = err;
  }
  eq(caught instanceof Error && (caught as Error).message, "old failure", "BREAKING-CONTROL 1 (no stale-failure handling) reproduces the stale-error red");
}
// 对照2（无条件写 connecting）：凭据提示用例应红。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  useRemoteStore.getState().applyStatus({
    hostId: "box",
    state: "pending_secret",
    secretPrompt: { promptId: "prompt-control", hostId: "box", host: "dev@box.test", kind: "password" },
  });
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "connecting" });
  eq(useRemoteStore.getState().pendingSecretPrompt, null, "BREAKING-CONTROL 2 (unconditional connecting write) reproduces the cleared-prompt red");
}
// 对照3（无条件回滚 = 不看引用）：新状态保留用例应红。
reset();
{
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "stopped", error: "old failure" });
  const prior = useRemoteStore.getState().statuses.box;
  useRemoteStore.getState().applyStatus({ hostId: "box", state: "connecting" });
  useRemoteStore.getState().applyStatus(prior!); // 无条件回滚会覆盖真实事件
  eq(useRemoteStore.getState().statuses.box?.state, "stopped", "BREAKING-CONTROL 3 (unconditional rollback) reproduces the overwritten-event red");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);

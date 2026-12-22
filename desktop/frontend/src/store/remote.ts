// remote mirrors the kernel-owned Remote-SSH surfaces: configured hosts,
// per-host connection status, forward snapshots, server-bootstrap state, the
// pending host-key fingerprint, and the dock's host/tab selection. None of it
// is persisted here — the kernel hydrates hosts/statuses on mount and emits
// remote:* updates thereafter.

import { create } from "zustand";

import type {
  RemoteConnectionStatus,
  RemoteFingerprintView,
  RemoteForwardView,
  RemoteHostView,
  RemoteServerView,
  RemoteSecretPromptView,
} from "../lib/types";

export type RemoteExplorerTab = "files" | "ports" | "server";

export type RemoteStatusPopoverRequest = {
  hostId: string;
  nonce: number;
};

export class RemoteConnectionTimeoutError extends Error {
  readonly hostId: string;

  constructor(hostId: string) {
    super(`Timed out connecting to ${hostId}`);
    this.name = "RemoteConnectionTimeoutError";
    this.hostId = hostId;
  }
}

export type RemoteState = {
  hosts: RemoteHostView[];
  statuses: Record<string, RemoteConnectionStatus>;
  forwards: Record<string, RemoteForwardView[]>;
  servers: Record<string, Record<string, RemoteServerView>>;
  pendingFingerprint: RemoteFingerprintView | null;
  pendingSecretPrompt: RemoteSecretPromptView | null;
  statusPopoverRequest: RemoteStatusPopoverRequest | null;
  explorerOpen: boolean;
  explorerHostId: string | null;
  explorerTab: RemoteExplorerTab;

  setHosts: (hosts: RemoteHostView[]) => void;
  applyStatus: (s: RemoteConnectionStatus) => void;
  setStatuses: (list: RemoteConnectionStatus[]) => void;
  hydrateStatuses: (list: RemoteConnectionStatus[]) => void;
  setForwards: (hostId: string, forwards: RemoteForwardView[]) => void;
  setServer: (s: RemoteServerView) => void;
  clearPendingFingerprint: (expected?: RemoteFingerprintView) => void;
  clearPendingSecretPrompt: (expected?: RemoteSecretPromptView) => void;
  requestStatusPopover: (hostId: string) => void;
  clearStatusPopoverRequest: (expected: RemoteStatusPopoverRequest) => void;
  openExplorer: (hostId: string) => void;
  closeExplorer: () => void;
  setExplorerTab: (tab: RemoteExplorerTab) => void;
};

export const useRemoteStore = create<RemoteState>((set) => ({
  hosts: [],
  statuses: {},
  forwards: {},
  servers: {},
  pendingFingerprint: null,
  pendingSecretPrompt: null,
  statusPopoverRequest: null,
  explorerOpen: false,
  explorerHostId: null,
  explorerTab: "files",

  setHosts: (hosts) => set({ hosts }),

  applyStatus: (s) =>
    set((state) => {
      const next: Partial<RemoteState> = {
        statuses: { ...state.statuses, [s.hostId]: s },
      };
      if (s.state === "pending_hostkey" && s.fingerprint) {
        next.pendingFingerprint = s.fingerprint;
      } else if (state.pendingFingerprint?.hostId === s.hostId) {
        // The pending prompt for this host resolved.
        next.pendingFingerprint = null;
      }
      if (s.state === "pending_secret" && s.secretPrompt) {
        next.pendingSecretPrompt = s.secretPrompt;
      } else if (state.pendingSecretPrompt?.hostId === s.hostId) {
        next.pendingSecretPrompt = null;
      }
      return next;
    }),

  setStatuses: (list) =>
    set(() => {
      const statuses: Record<string, RemoteConnectionStatus> = {};
      for (const s of list) statuses[s.hostId] = s;
      return { statuses };
    }),

  hydrateStatuses: (list) =>
    set((state) => {
      const statuses = { ...state.statuses };
      for (const s of list) {
        if (!statuses[s.hostId]) statuses[s.hostId] = s;
      }
      return { statuses };
    }),

  setForwards: (hostId, forwards) =>
    set((state) => ({ forwards: { ...state.forwards, [hostId]: forwards } })),

  setServer: (s) =>
    set((state) => ({
      servers: {
        ...state.servers,
        [s.hostId]: { ...state.servers[s.hostId], [s.workspace]: s },
      },
    })),

  clearPendingFingerprint: (expected) =>
    set((state) => {
      if (expected && (
        state.pendingFingerprint?.hostId !== expected.hostId ||
        state.pendingFingerprint?.sha256 !== expected.sha256
      )) return state;
      return { pendingFingerprint: null };
    }),

  clearPendingSecretPrompt: (expected) =>
    set((state) => {
      if (expected && (
        state.pendingSecretPrompt?.promptId !== expected.promptId ||
        state.pendingSecretPrompt?.hostId !== expected.hostId ||
        state.pendingSecretPrompt?.kind !== expected.kind ||
        state.pendingSecretPrompt?.identity !== expected.identity
      )) return state;
      return { pendingSecretPrompt: null };
    }),

  requestStatusPopover: (hostId) =>
    set((state) => ({
      statusPopoverRequest: {
        hostId,
        nonce: (state.statusPopoverRequest?.nonce ?? 0) + 1,
      },
    })),

  clearStatusPopoverRequest: (expected) =>
    set((state) => (
      state.statusPopoverRequest?.hostId === expected.hostId &&
      state.statusPopoverRequest.nonce === expected.nonce
        ? { statusPopoverRequest: null }
        : state
    )),

  openExplorer: (hostId) => set({ explorerOpen: true, explorerHostId: hostId }),
  closeExplorer: () => set({ explorerOpen: false }),
  setExplorerTab: (tab) => set({ explorerTab: tab }),
}));

export function waitForRemoteConnection(hostId: string, timeoutMs = 60_000): Promise<void> {
  const connected = (state?: RemoteConnectionStatus["state"]) => state === "connected" || state === "degraded";
  const current = useRemoteStore.getState().statuses[hostId];
  if (connected(current?.state)) return Promise.resolve();
  if (current?.state === "stopped" && current.error) return Promise.reject(new Error(current.error));

  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (err?: Error) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      unsubscribe();
      if (err) reject(err);
      else resolve();
    };
    const unsubscribe = useRemoteStore.subscribe((state) => {
      const status = state.statuses[hostId];
      if (connected(status?.state)) finish();
      else if (status?.state === "stopped" && status.error) finish(new Error(status.error));
    });
    const timer = setTimeout(() => finish(new RemoteConnectionTimeoutError(hostId)), timeoutMs);
  });
}

// Baseline-aware wait used by the unified connect entry: a verdict is only
// drawn from a status object that is referentially newer than `baseline`.
// This is what keeps a previous attempt's stopped+error snapshot (or a
// credential/host-key prompt already on screen) from ending this attempt
// early — only a genuinely fresh event can settle it. The current snapshot is
// re-read first, so an event that lands before the caller's launch promise
// resolves is still honored.
function awaitFreshRemoteConnection(
  hostId: string,
  baseline: RemoteConnectionStatus | undefined,
  timeoutMs: number,
): Promise<void> {
  const connected = (state?: RemoteConnectionStatus["state"]) => state === "connected" || state === "degraded";
  const current = useRemoteStore.getState().statuses[hostId];
  if (current && current !== baseline) {
    if (connected(current.state)) return Promise.resolve();
    if (current.state === "stopped" && current.error) return Promise.reject(new Error(current.error));
  }

  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (err?: Error) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      unsubscribe();
      if (err) reject(err);
      else resolve();
    };
    const unsubscribe = useRemoteStore.subscribe((state) => {
      const status = state.statuses[hostId];
      if (!status || status === baseline) return;
      if (connected(status.state)) finish();
      else if (status.state === "stopped" && status.error) finish(new Error(status.error));
    });
    const timer = setTimeout(() => finish(new RemoteConnectionTimeoutError(hostId)), timeoutMs);
  });
}

function hasPendingPromptFor(hostId: string): boolean {
  const state = useRemoteStore.getState();
  return state.pendingFingerprint?.hostId === hostId || state.pendingSecretPrompt?.hostId === hostId;
}

// In-flight launch promises, held briefly per host so two adjacent clicks can
// not trigger the same launch twice. Released on settle (resolve, reject,
// timeout) with a reference check so a later attempt's entry is never removed.
const inFlightConnects = new Map<string, Promise<void>>();

export type RemoteConnectAwaitOptions = {
  timeoutMs?: number;
};

// tl2361 D1: one shared prepare → launch → await path for every entry that
// needs the host connected before it continues. Callers inject the launch
// callback; this module never imports App, components, or the bridge. Every
// click re-reads getState — no render-closure statuses may decide the branch.
//
// Pre-launch reality → action:
// - pending hostkey / secret prompt on this host: do not write, do not
//   re-launch; keep the prompt and wait for the real result. Even when the
//   visible status still shows the previous error, the old error must not end
//   this attempt early.
// - a connect/reconnect already running for this host: reuse the wait, do not
//   start another one.
// - connected or degraded: nothing to do.
// - only a previous stopped-with-error: keep the old object, put this
//   attempt's single temporary connecting object on the host, then launch. If
//   the fresh event lands before the launch promise resolves, the await still
//   reads the current snapshot first.
// - no status, or a plain stop without error: launch and wait. A stopped
//   without error is not a failure; other hosts are never touched.
//
// A direct launch rejection or the wait timing out propagates the real error
// to the caller. The temporary connecting object is only rolled back while
// the live record is still that exact object and no new prompt appeared —
// never by state string matching, and any genuinely newer connecting/stop/
// auth/terminal event is kept. Normal failures stay owned by status events.
export async function connectAndAwaitRemoteHost(
  hostId: string,
  launch: () => Promise<unknown>,
  options?: RemoteConnectAwaitOptions,
): Promise<void> {
  const timeoutMs = options?.timeoutMs ?? 60_000;

  const inFlight = inFlightConnects.get(hostId);
  if (inFlight) return inFlight;

  const current = useRemoteStore.getState().statuses[hostId];
  const state = current?.state;

  if (state === "connected" || state === "degraded") return;
  if (state === "connecting" || state === "reconnecting") {
    return waitForRemoteConnection(hostId, timeoutMs);
  }
  if (hasPendingPromptFor(hostId)) {
    return awaitFreshRemoteConnection(hostId, current, timeoutMs);
  }

  const priorFailure = state === "stopped" && !!current?.error;
  const prior = priorFailure ? current : undefined;
  const temp = priorFailure ? ({ hostId, state: "connecting" } as RemoteConnectionStatus) : undefined;
  if (temp) useRemoteStore.getState().applyStatus(temp);

  const attempt = (async () => {
    // Restore the pre-launch record only while the live entry is still this
    // attempt's own temporary object and no prompt surfaced meanwhile.
    const rollbackTemp = () => {
      if (!temp) return;
      const live = useRemoteStore.getState();
      if (live.statuses[hostId] !== temp) return;
      if (hasPendingPromptFor(hostId)) return;
      if (prior) live.applyStatus(prior);
      else {
        const statuses = { ...live.statuses };
        delete statuses[hostId];
        useRemoteStore.setState({ statuses });
      }
    };
    try {
      await launch();
    } catch (err) {
      rollbackTemp();
      throw err;
    }
    try {
      await awaitFreshRemoteConnection(hostId, temp ?? current, timeoutMs);
    } catch (err) {
      rollbackTemp();
      throw err;
    }
  })();

  inFlightConnects.set(hostId, attempt);
  // Release on settle with a both-branch then(): a finally() chain would
  // propagate the rejection into an unobserved promise and crash the process.
  const release = () => {
    if (inFlightConnects.get(hostId) === attempt) inFlightConnects.delete(hostId);
  };
  attempt.then(release, release);
  return attempt;
}

// tl2573: async existence probe for local link targets in chat Markdown.
//
// The link chip is a pure presentation layer over this probe: when the probe
// is unavailable (bridge missing, IPC failure, timeout, remote share) the chip
// must degrade to the behaviour it had before this layer existed — no warning,
// actions decided by the backend at click time. A probe failure is therefore
// reported as `null` ("unavailable"), never as a guessed state.
//
// Dedup key = tab + target kind + path (the same file under two tabs is two
// keys: a relative path resolves against each tab's own workspace root).
// In-flight probes are shared, settled results live for a short TTL, and at
// most LOCAL_LINK_PROBE_CONCURRENCY probes run at once so a long history of
// links cannot fan out into a burst of filesystem calls.

import { useCallback, useEffect, useRef, useState } from "react";
import type { RefObject } from "react";
import { app } from "./bridge";
import type { LocalLinkTargetView } from "./bridge";
import type { LocalLinkTarget } from "./localFileUrl";

export type { LocalLinkTargetView };
export type LocalLinkTargetStatus = LocalLinkTargetView["status"];

/** The two LocalLinkTarget variants that carry a path ("other" is never probed). */
type PathLinkTarget = Extract<LocalLinkTarget, { kind: "absolute" | "relative" }>;

export const LOCAL_LINK_PROBE_TTL_MS = 5_000;
export const LOCAL_LINK_PROBE_CONCURRENCY = 4;
export const LOCAL_LINK_PROBE_TIMEOUT_MS = 4_000;

const STATUSES: ReadonlySet<string> = new Set<LocalLinkTargetStatus>([
  "exists", "missing", "no-root", "outside", "invalid", "denied", "unknown",
]);
const NO_ROOT: LocalLinkTargetView = { status: "no-root", path: "", isDir: false, openable: false };

/** UNC targets (\\server\share, //server/share): a stat can hit the network. */
export function isRemoteLocalPath(path: string): boolean {
  const slash = path.replace(/\\/g, "/");
  return slash.startsWith("//");
}

function normalizeView(raw: unknown): LocalLinkTargetView | null {
  if (!raw || typeof raw !== "object") return null;
  const view = raw as Record<string, unknown>;
  if (typeof view.status !== "string" || !STATUSES.has(view.status)) return null;
  return {
    status: view.status as LocalLinkTargetStatus,
    path: typeof view.path === "string" ? view.path : "",
    isDir: view.isDir === true,
    openable: view.openable === true,
  };
}

async function askBridge(tabId: string, target: PathLinkTarget): Promise<LocalLinkTargetView | null> {
  const bridge = app as unknown as Record<string, unknown>;
  const modern: unknown = bridge.ResolveLocalLinkTargetForTab;
  if (typeof modern === "function") {
    const raw = await (modern as (t: string, p: string) => Promise<unknown>).call(app, tabId, target.path);
    return normalizeView(raw);
  }
  // No state-bearing probe: an absolute target stays undecided (the chip keeps
  // its pre-tl2573 optimistic behaviour and the backend decides at open time).
  if (target.kind !== "relative") return null;
  // Relative targets fall back to the legacy probe — the same call the
  // relative chip used before. Its blank answer cannot tell "missing" from
  // "no root" / "outside" / "refused", so it is reported as unknown, never
  // as missing.
  const legacy: unknown = bridge.ResolveOpenablePathForTab;
  if (typeof legacy !== "function") return null;
  const legacyPath = await (legacy as (t: string, p: string) => Promise<unknown>).call(app, tabId, target.path);
  return typeof legacyPath === "string" && legacyPath
    ? { status: "exists", path: legacyPath, isDir: /[\\/]$/.test(target.path), openable: true }
    : { status: "unknown", path: "", isDir: false, openable: false };
}

type Outcome = { view: LocalLinkTargetView | null; timedOut: boolean };

async function runProbe(tabId: string, target: PathLinkTarget): Promise<Outcome> {
  let timer: ReturnType<typeof setTimeout> | null = null;
  const timeout = new Promise<Outcome>((resolve) => {
    timer = setTimeout(() => resolve({ view: null, timedOut: true }), LOCAL_LINK_PROBE_TIMEOUT_MS);
  });
  const work = (async (): Promise<Outcome> => {
    try {
      return { view: await askBridge(tabId, target), timedOut: false };
    } catch {
      return { view: null, timedOut: false };
    }
  })();
  try {
    return await Promise.race([work, timeout]);
  } finally {
    if (timer !== null) clearTimeout(timer);
  }
}

type CacheEntry = { view: LocalLinkTargetView | null; at: number };
const cache = new Map<string, CacheEntry>();
const inflight = new Map<string, Promise<LocalLinkTargetView | null>>();
let active = 0;
const waiting: Array<() => void> = [];

function acquireSlot(): Promise<void> | null {
  if (active < LOCAL_LINK_PROBE_CONCURRENCY) {
    active += 1;
    return null;
  }
  return new Promise<void>((resolve) => { waiting.push(resolve); });
}

function releaseSlot(): void {
  const next = waiting.shift();
  // Hand the slot straight to the next waiter (active stays as it is).
  if (next) next();
  else active -= 1;
}

function probeKey(tabId: string, target: PathLinkTarget): string {
  return `${tabId}\u0000${target.kind}\u0000${target.path}`;
}

/**
 * Resolve one local link target. `null` means the probe could not decide
 * (unavailable, timed out, or a remote path that is not probed automatically).
 * `force` bypasses the TTL cache and the remote-path skip for an explicit action.
 */
export function probeLocalLinkTarget(
  tabId: string,
  target: LocalLinkTarget,
  options: { force?: boolean } = {},
): Promise<LocalLinkTargetView | null> {
  // "other" is not a local path at all: nothing to probe.
  if (target.kind === "other") return Promise.resolve(null);
  const force = options.force === true;
  if (target.kind === "relative" && !tabId) return Promise.resolve(NO_ROOT);
  if (!force && isRemoteLocalPath(target.path)) return Promise.resolve(null);
  const key = probeKey(tabId, target);
  if (!force) {
    const hit = cache.get(key);
    if (hit && Date.now() - hit.at < LOCAL_LINK_PROBE_TTL_MS) return Promise.resolve(hit.view);
    const shared = inflight.get(key);
    if (shared) return shared;
  }
  const promise = (async (): Promise<LocalLinkTargetView | null> => {
    const slot = acquireSlot();
    if (slot) await slot;
    try {
      const outcome = await runProbe(tabId, target);
      if (!outcome.timedOut) cache.set(key, { view: outcome.view, at: Date.now() });
      return outcome.view;
    } finally {
      releaseSlot();
    }
  })().then((view) => {
    if (inflight.get(key) === promise) inflight.delete(key);
    return view;
  });
  inflight.set(key, promise);
  return promise;
}

export type LocalLinkProbeState =
  | { state: "unchecked" }
  | { state: "checking" }
  | { state: "unavailable" }
  | { state: "resolved"; view: LocalLinkTargetView };

const UNCHECKED: LocalLinkProbeState = { state: "unchecked" };

/**
 * Per-link probe state. Probing starts only once the element is visible (no
 * IntersectionObserver → treated as visible), re-runs when the target changes,
 * and late answers for a superseded target are dropped by revision.
 */
export function useLocalLinkProbe(
  tabId: string,
  target: LocalLinkTarget | null,
  ref: RefObject<Element | null>,
): {
  state: LocalLinkProbeState;
  verify: () => Promise<LocalLinkTargetView | null>;
  refresh: () => Promise<LocalLinkTargetView | null>;
  refreshIfStale: () => void;
} {
  const [state, setState] = useState<LocalLinkProbeState>(UNCHECKED);
  const [visible, setVisible] = useState(() => typeof IntersectionObserver === "undefined");
  const revisionRef = useRef(0);
  const resolvedAtRef = useRef(0);
  const kind = target?.kind ?? "";
  const path = target && target.kind !== "other" ? target.path : "";
  const isLocal = kind === "absolute" || kind === "relative";

  useEffect(() => {
    const element = ref.current;
    if (typeof IntersectionObserver === "undefined") {
      setVisible(true);
      return;
    }
    if (!element) return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) setVisible(true);
    }, { rootMargin: "160px" });
    observer.observe(element);
    return () => observer.disconnect();
  }, [ref]);

  useEffect(() => {
    const current = pathLinkTarget(kind, path);
    if (!current || !visible) return;
    const revision = ++revisionRef.current;
    let live = true;
    // A changed target must never keep the previous target's warning while
    // its own answer is pending.
    setState({ state: "checking" });
    void probeLocalLinkTarget(tabId, current).then((view) => {
      if (!live || revision !== revisionRef.current) return;
      if (view) {
        resolvedAtRef.current = Date.now();
        setState({ state: "resolved", view });
      } else {
        setState({ state: "unavailable" });
      }
    });
    return () => { live = false; };
    // The target is decomposed into primitives so a re-render carrying an
    // equal target (streaming re-parses re-create the object) does not re-probe.
  }, [visible, tabId, kind, path]);

  const apply = useCallback((revision: number, view: LocalLinkTargetView | null) => {
    if (revision !== revisionRef.current) return null;
    if (view) {
      resolvedAtRef.current = Date.now();
      setState({ state: "resolved", view });
    } else {
      setState({ state: "unavailable" });
    }
    return view;
  }, []);

  // `verify` is the pre-action re-check (click / middle click): it goes through
  // the TTL cache, so a fresh result costs no IPC and a stale one re-probes.
  const verify = useCallback(async (): Promise<LocalLinkTargetView | null> => {
    const current = pathLinkTarget(kind, path);
    if (!current) return null;
    const revision = ++revisionRef.current;
    return apply(revision, await probeLocalLinkTarget(tabId, current));
  }, [apply, tabId, kind, path]);

  // `refresh` forces a fresh probe (hover / focus after the TTL expired).
  const refresh = useCallback(async (): Promise<LocalLinkTargetView | null> => {
    const current = pathLinkTarget(kind, path);
    if (!current) return null;
    const revision = ++revisionRef.current;
    return apply(revision, await probeLocalLinkTarget(tabId, current, { force: true }));
  }, [apply, tabId, kind, path]);

  const refreshIfStale = useCallback(() => {
    if (!isLocal || resolvedAtRef.current === 0) return;
    if (Date.now() - resolvedAtRef.current < LOCAL_LINK_PROBE_TTL_MS) return;
    void refresh();
  }, [isLocal, refresh]);

  return { state, verify, refresh, refreshIfStale };
}

function pathLinkTarget(kind: string, path: string): PathLinkTarget | null {
  if (kind === "absolute") return { kind: "absolute", path };
  if (kind === "relative") return { kind: "relative", path };
  return null;
}

/** Test seam: forget every cached/in-flight probe and slot counter. */
export function __resetLocalLinkProbeForTests(): void {
  cache.clear();
  inflight.clear();
  active = 0;
  waiting.length = 0;
}

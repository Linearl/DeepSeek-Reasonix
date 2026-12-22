// mcpStatus aggregates the bridge's MCP server snapshot (lib/types ServerView)
// into the single status-bar chip state task 559 defines: the chip only takes
// space while the fleet is NOT fully settled —
//   connecting  → "连接中 n/N" with a spinner
//   failed      → "MCP 失败 m" (click opens the MCP management page)
//   otherwise   → hidden (all connected, or only deferred/disabled servers:
//                 that steady state carries no information worth the noise).

import type { ServerView } from "./types";

export type McpStatusSummary =
  | { state: "hidden" }
  | { state: "connecting"; connecting: number; connected: number; total: number }
  | { state: "failed"; failed: number };

/** Servers expected to reach "connected" on their own; deferred/disabled are out of scope. */
export function summarizeMcpServers(servers: readonly ServerView[]): McpStatusSummary {
  let failed = 0;
  let connecting = 0;
  let connected = 0;
  for (const server of servers ?? []) {
    if (server.status === "failed") failed += 1;
    // "initializing" and a live "connecting" runtimeState both mean the server
    // is actively coming up — even a deferred/on-demand one started by hand.
    else if (server.status === "initializing" || server.runtimeState === "connecting") connecting += 1;
    else if (server.status === "connected") connected += 1;
    // disabled / deferred / unknown steady states carry no chip information
  }
  const total = connecting + connected + failed;
  if (failed > 0) return { state: "failed", failed };
  if (connecting > 0) return { state: "connecting", connecting, connected, total };
  return { state: "hidden" };
}

/**
 * Field-by-field equality of the snapshots the chip renders (tl2360). The
 * previous string signature covered only name/status/runtimeState/availability,
 * so a same-name failure that only changed its error text or authStatus was
 * dropped at the store's publish gate — the advice popover kept showing the
 * first failure's classification, raw error and clipboard payload. Equality is
 * explicit now: array length, then per-item (original order) name, status,
 * runtimeState and availability (the latter two keep the old empty-value
 * normalization). While a server is "failed", its authStatus and FULL error
 * text also compare verbatim — no trim, no lowercasing, no digest — because
 * they drive the popover's kind, suggestion, expanded details and copy.
 * Deliberately NOT a joined signature (no separator collisions), not sorted,
 * not a deep whole-object compare, and no side cache of error text. Any
 * difference returns false immediately.
 */
export function sameMcpStatusSnapshot(previous: readonly ServerView[], next: readonly ServerView[]): boolean {
  const prev = previous ?? [];
  const nextList = next ?? [];
  if (prev.length !== nextList.length) return false;
  for (let i = 0; i < prev.length; i += 1) {
    const a = prev[i];
    const b = nextList[i];
    if (a.name !== b.name) return false;
    if (a.status !== b.status) return false;
    if ((a.runtimeState ?? "") !== (b.runtimeState ?? "")) return false;
    if ((a.availability ?? "") !== (b.availability ?? "")) return false;
    if (a.status === "failed") {
      if ((a.authStatus ?? "") !== (b.authStatus ?? "")) return false;
      if ((a.error ?? "") !== (b.error ?? "")) return false;
    }
  }
  return true;
}

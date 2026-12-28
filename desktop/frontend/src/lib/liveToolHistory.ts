import { sameSessionHydrateIdentity } from "./hydrateHistoryApply";
import { foregroundRunningFromRuntimeMeta } from "./runtimeMeta";
import type { TabMeta } from "./types";
import type { Item, State } from "./useController";

type Tool = Extract<Item, { kind: "tool" }>;

// A ticket resets the visible transcript before reloading its durable page.
// Keep dispatch evidence only from the target tab's original live binding.
export function returningTools(tab: TabMeta, resident?: State): Tool[] {
  if (!resident?.running || !foregroundRunningFromRuntimeMeta(tab) ||
      !tab.turnId || resident.activeTurnId !== tab.turnId ||
      !tab.runtime?.epoch || (resident.runtimeStatusEpoch ?? resident.meta?.runtime?.epoch) !== tab.runtime.epoch ||
      resident.meta?.sessionGeneration !== tab.sessionGeneration ||
      !sameSessionHydrateIdentity(tab, resident.meta)) return [];
  return resident.items.filter((item): item is Tool =>
    item.kind === "tool" && item.status === "running" && item.turnId === tab.turnId);
}

// Keep only identity while history is in flight. Retaining State here keeps
// the whole transcript and its attachments alive.
export function toolPageOwner(state?: State) {
  const epoch = state?.runtimeStatusEpoch ?? state?.meta?.runtime?.epoch;
  const turn = state?.activeTurnId;
  if (!state?.running || !turn || !epoch || !state.meta?.sessionPath) return;
  const dispatched = new Set(state.items.flatMap(row =>
    row.kind === "tool" && row.turnId === turn && row.status === "running" ? [row.id] : []));
  if (dispatched.size) return { epoch, turn, sessionGen: state.sessionGen, dispatched,
    sessionPath: state.meta.sessionPath, sessionGeneration: state.meta.sessionGeneration };
}

// A result can arrive, followed by turn_done, before a ticket's old page.
// Only the exact page owner can supply terminal evidence after the turn ends.
export function settledPageTools(page: Item[], owner: ReturnType<typeof toolPageOwner>, state?: State): Item[] {
  if (!owner || !state || state.running || state.activeTurnId || state.lastTurnIdAtDone !== owner.turn ||
      state.sessionGen !== owner.sessionGen || state.meta?.sessionGeneration !== owner.sessionGeneration ||
      (state.runtimeStatusEpoch ?? state.meta?.runtime?.epoch) !== owner.epoch ||
      !sameSessionHydrateIdentity(owner, state.meta)) return page;
  return matchTools(page, state.items, owner.turn, owner.dispatched);
}

export function reconcileLiveTools(page: Item[], state: State): Item[] {
  if (!state.running || !state.activeTurnId || !state.items.length) return page;
  return matchTools(page, state.items, state.activeTurnId);
}

// Only fill calls missing a result. A result already read from disk wins.
function matchTools(page: Item[], rows: Item[], turn: string, settled?: Set<string>): Item[] {
  const dispatched = new Map<string, Tool>();
  for (const row of rows) {
    if (row.kind === "tool" && row.turnId === turn && row.status !== "stopped") {
      if (settled && (!settled.has(row.id) || row.status === "running")) continue;
      dispatched.set(row.id, row);
    }
  }
  if (!dispatched.size) return page;
  return page.map(row => {
    if (row.kind !== "tool" || row.status !== "stopped" || (row.turnId && row.turnId !== turn)) return row;
    const live = dispatched.get(row.id);
    return live && live.name === row.name ? live : row;
  });
}

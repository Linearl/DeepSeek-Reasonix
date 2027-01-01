import { create } from "zustand";
import type { HeartbeatTask } from "../custom/features/heartbeat/heartbeat.types";
import type { HeartbeatFrequencyType } from "../custom/features/heartbeat/heartbeat.presentation";
// tl1851: "topicId" joined the editable fields — the panel's session picker can
// re-bind an existing task. The reconcile loop below now treats it like any
// user-owned field: a locally picked binding survives a remote reconcile, and a
// genuinely conflicting remote change (first-run self-bind while the user was
// picking) surfaces as a conflict instead of being silently overwritten.
// tl2172: "priority" joined the same way — the editor's priority picker must
// survive a remote reconcile (tool-side upsert) like every user-owned field.
export const automationEditableFields = ["title", "prompt", "interval", "precheck", "missedRunGraceMinutes", "enabled", "scope", "workspaceRoot", "approvalMode", "newConversationEachRun", "reuseSession", "topicId", "maxRuns", "priority", "notifyChannels", "timeWindowStart", "timeWindowEnd", "provider", "model", "goalMode", "goalText"] as const;
type Field = typeof automationEditableFields[number];
export type AutomationDraft = {
  baseline: HeartbeatTask | null; draft: HeartbeatTask; conflicts: Field[];
  taskRevision?: number;
  missing: boolean; busy: boolean; error: boolean; version: number;
  frequency: HeartbeatFrequencyType; tab: "configuration" | "history";
};
export function frequencyOf(interval: string): HeartbeatFrequencyType {
  const cycle = interval.match(/\|(daily|weekly|biweekly|monthly|yearly)/)?.[1];
  return cycle ? cycle as HeartbeatFrequencyType : interval.trim().split(/\s+/).length >= 5 ? "cron" : "interval";
}
// The single-task endpoint accepts changed configuration fields only. Match
// omitempty on the Go side so reverting a checkbox or a limit clears dirty.
export function automationTaskChanges(entry: AutomationDraft): Partial<HeartbeatTask> {
  const changes: Partial<HeartbeatTask> = {};
  if (!entry.baseline) return changes;
  for (const key of automationEditableFields) {
    if (key === "enabled" || key === "precheck" || key === "missedRunGraceMinutes" || key === "scope" || key === "workspaceRoot") continue;
    const empty = key === "maxRuns" ? 0
      : key === "newConversationEachRun" || key === "reuseSession" || key === "goalMode" || key === "notifyChannels" ? false : "";
    const value = entry.draft[key] ?? empty;
    if (value !== (entry.baseline[key] ?? empty)) Object.assign(changes, { [key]: value });
  }
  return changes;
}
export function automationDraftDirty(entry: AutomationDraft): boolean {
  return !entry.baseline || automationEditableFields.some((key) => entry.draft[key] !== entry.baseline?.[key]);
}
function createEntry(task: HeartbeatTask, isNew: boolean): AutomationDraft {
  return { baseline: isNew ? null : { ...task }, draft: { ...task }, conflicts: [], missing: false,
    busy: false, error: false, version: 0, frequency: frequencyOf(task.interval), tab: "configuration" };
}
export function reconcileAutomationDraft(entry: AutomationDraft, current?: HeartbeatTask): AutomationDraft {
  if (!entry.baseline) return current ? { ...entry, conflicts: [...automationEditableFields] } : entry;
  if (!current) return { ...entry, missing: true };
  // Keep all current engine state and unrecognized fields, including removals.
  // Only overlay edits the user actually made against the previous baseline.
  const draft = { ...current };
  const conflicts = new Set(entry.conflicts);
  for (const key of automationEditableFields) {
    const localChanged = entry.draft[key] !== entry.baseline[key];
    const remoteChanged = current[key] !== entry.baseline[key];
    if (localChanged) Object.assign(draft, { [key]: entry.draft[key] });
    if (localChanged && remoteChanged && draft[key] !== current[key]) conflicts.add(key);
    if (draft[key] === current[key]) conflicts.delete(key);
  }
  return { ...entry, baseline: { ...current }, draft, missing: false, conflicts: [...conflicts],
    frequency: draft.interval === entry.draft.interval ? entry.frequency : frequencyOf(draft.interval) };
}
type Store = {
  entries: Record<string, AutomationDraft>;
  ensure: (task: HeartbeatTask, isNew?: boolean) => void;
  edit: (id: string, update: (task: HeartbeatTask) => HeartbeatTask) => void;
  ui: (id: string, patch: Partial<Pick<AutomationDraft, "frequency" | "tab">>) => void;
  reconcile: (tasks: HeartbeatTask[]) => void;
  reconcileOne: (task: HeartbeatTask, revision: number) => boolean;
  begin: (id: string) => number | null;
  finish: (id: string, version: number, saved?: HeartbeatTask) => void;
  settle: (id: string, version: number, success: boolean) => void;
  discard: (id: string) => void;
  remove: (id: string) => void;
};
export const useAutomationDraftStore = create<Store>((set, get) => ({
  entries: {},
  ensure: (task, isNew = false) => { if (!get().entries[task.id]) set((s) => ({ entries: { ...s.entries, [task.id]: createEntry(task, isNew) } })); },
  edit: (id, update) => set((s) => {
    const entry = s.entries[id]; if (!entry || entry.busy) return s;
    return { entries: { ...s.entries, [id]: { ...entry, draft: update(entry.draft), version: entry.version + 1 } } };
  }),
  ui: (id, patch) => set((s) => { const entry = s.entries[id]; return !entry || entry.busy ? s : { entries: { ...s.entries, [id]: { ...entry, ...patch } } }; }),
  reconcile: (tasks) => set((s) => ({ entries: Object.fromEntries(Object.entries(s.entries).map(([id, entry]) => [id, reconcileAutomationDraft(entry, tasks.find((task) => task.id === id))])) })),
  reconcileOne: (task, revision) => {
    const entry = get().entries[task.id];
    if (entry && (entry.busy || !entry.baseline || entry.baseline.createdAt !== task.createdAt
      || (entry.taskRevision ?? 0) > revision)) return false;
    const next = entry ? reconcileAutomationDraft(entry, task) : createEntry(task, false);
    set((s) => ({ entries: { ...s.entries, [task.id]: { ...next, taskRevision: revision, error: false } } }));
    return true;
  },
  begin: (id) => {
    const entry = get().entries[id]; if (!entry || entry.busy) return null;
    const version = entry.version + 1;
    set((s) => ({ entries: { ...s.entries, [id]: { ...entry, version, busy: true, error: false } } })); return version;
  },
  finish: (id, version, saved) => set((s) => {
    const entry = s.entries[id]; if (!entry || entry.version !== version) return s;
    return { entries: { ...s.entries, [id]: saved ? { ...createEntry(saved, false), version, tab: entry.tab } : { ...entry, busy: false, error: true } } };
  }),
  settle: (id, version, success) => set((s) => { const entry = s.entries[id]; return !entry || entry.version !== version ? s : { entries: { ...s.entries, [id]: { ...entry, busy: false, error: !success } } }; }),
  discard: (id) => set((s) => {
    const entry = s.entries[id]; if (!entry || entry.busy) return s;
    const entries = { ...s.entries };
    if (entry.baseline && !entry.missing) entries[id] = { ...createEntry(entry.baseline, false), taskRevision: entry.taskRevision }; else delete entries[id];
    return { entries };
  }),
  remove: (id) => set((s) => { const entries = { ...s.entries }; delete entries[id]; return { entries }; }),
}));

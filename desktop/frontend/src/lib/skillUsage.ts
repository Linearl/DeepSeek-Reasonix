export const usageResults = ["loaded", "success", "failure", "cancelled", "unfinished"] as const;
export const usageStates = ["used", "observed", "new", "insufficient", "disabled", "archived"] as const;
export const usageBuckets = ["recent", "month", "quarter", "old", "observed", "never", "disabled", "archived"] as const;
export const usageColumns = ["name", "source", "count", "latest", "days"] as const;
export const usageWindows = [7, 30, 90, 0] as const;

type Result = typeof usageResults[number];
type Trigger = "explicit" | "auto";
type UsageState = typeof usageStates[number];
type Bucket = typeof usageBuckets[number];
export type UsageColumn = typeof usageColumns[number];
export type UsageWindow = typeof usageWindows[number];

export interface SkillCall {
  id: string;
  parent: string;
  at: number;
  entry: string;
  trigger: Trigger;
  form: string;
  result: Result;
  version: string;
  host: string;
}

export interface SkillUsageItem {
  name: string;
  scope: string;
  plugin: string;
  path: string;
  visible: boolean;
  enabled: boolean;
  shadowed?: boolean;
  available: boolean;
  firstSeen: number;
  since: number;
  calls: SkillCall[];
}

export interface SkillUsageReport {
  started: number;
  since: number;
  last: number;
  now: number;
  version: string;
  gap: number;
  unattributed: number;
  items: SkillUsageItem[];
}

export interface UsageRow {
  key: string;
  item: SkillUsageItem;
  name: string;
  source: string;
  counts: Record<Result | Trigger, number>;
  count: number;
  latest: number;
  days: number | null;
  state: UsageState;
  bucket: Bucket;
}

export interface UsageFilters {
  range: UsageWindow;
  search: string;
  source: string;
  state: UsageState | "";
  trigger: Trigger | "";
  result: Result | "";
  sort: UsageColumn;
  descending: boolean;
}

export const defaultUsageFilters: UsageFilters = {
  range: 30, search: "", source: "", state: "", trigger: "", result: "", sort: "count", descending: true,
};

const day = 86_400_000;
export const unusedDays = 90;

export function coveredDays(start: number, end: number) {
  return start ? Math.max(0, Math.floor((end - start) / day)) : 0;
}

function calendarDay(ms: number) {
  const d = new Date(ms);
  return Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / day;
}

export function localStamp(ms: number, dateOnly = false) {
  if (!ms) return "—";
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, "0");
  const date = [d.getFullYear(), pad(d.getMonth() + 1), pad(d.getDate())].join("-");
  return dateOnly ? date : date + " " + [d.getHours(), d.getMinutes(), d.getSeconds()].map(pad).join(":");
}

function windowBounds(now: number, range: UsageWindow) {
  const next = new Date(now);
  next.setHours(24, 0, 0, 0);
  const first = new Date(next);
  first.setDate(first.getDate() - range);
  return { from: range ? first.getTime() : 0, until: next.getTime() };
}

function stateOf(item: SkillUsageItem, latest: number, report: SkillUsageReport): UsageState {
  if (!item.visible) return "archived";
  if (!item.enabled) return "disabled";
  if (latest) return "used";
  if (item.shadowed) return "insufficient";
  if (coveredDays(Math.max(report.started, report.since, report.gap, item.since), report.last) >= unusedDays
      && item.since && report.since && (item.available || item.scope === "builtin")) return "observed";
  if (item.firstSeen > report.started && item.firstSeen <= report.now && coveredDays(item.firstSeen, report.now) < unusedDays) return "new";
  return "insufficient";
}

function bucketOf(state: UsageState, days: number | null): Bucket {
  if (state === "archived" || state === "disabled" || state === "observed") return state;
  if (days == null) return "never";
  return days < 30 ? "recent" : days < 60 ? "month" : days < unusedDays ? "quarter" : "old";
}

export function projectUsage(report: SkillUsageReport, filters: UsageFilters, sourceLabel: (skill: SkillUsageItem) => string) {
  const { from, until } = windowBounds(report.now, filters.range);
  const today = calendarDay(report.now);
  const query = filters.search.trim().toLocaleLowerCase();
  const sources = new Set<string>();
  const originals = new Map<string, string[]>();
  for (const item of report.items) {
    const label = JSON.stringify([item.name, sourceLabel(item), item.visible]);
    const paths = originals.get(label) ?? [];
    paths.push(item.path);
    originals.set(label, paths);
  }
  const buckets: Record<Bucket, number> = { recent: 0, month: 0, quarter: 0, old: 0, observed: 0, never: 0, disabled: 0, archived: 0 };
  const rows: UsageRow[] = [];
  let total = 0;
  let archived = 0;
  for (const item of report.items) {
    const label = sourceLabel(item);
    const paths = originals.get(JSON.stringify([item.name, label, item.visible]))!;
    const source = paths.length === 1 ? label : label + " · " + (paths.sort().indexOf(item.path) + 1);
    sources.add(label);
    if (!item.visible) archived++;
    if (filters.state === "archived" ? item.visible : !item.visible) continue;
    if (filters.source && label !== filters.source) continue;
    if (query && ![item.name, source, item.path].some(value => value.toLocaleLowerCase().includes(query))) continue;
    const counts = { explicit: 0, auto: 0, loaded: 0, success: 0, failure: 0, cancelled: 0, unfinished: 0 };
    let latest = 0;
    let matches = !filters.trigger && !filters.result;
    for (const call of item.calls) {
      if (call.at >= until) continue;
      latest = Math.max(latest, call.at);
      if ((filters.trigger && call.trigger !== filters.trigger) || (filters.result && call.result !== filters.result)) continue;
      matches = true;
      if (call.at < from) continue;
      counts[call.trigger]++;
      counts[call.result]++;
    }
    const count = counts.explicit + counts.auto;
    if (!matches) continue;
    const state = stateOf(item, latest, report);
    if (filters.state && state !== filters.state) continue;
    const days = latest ? today - calendarDay(latest) : null;
    const bucket = bucketOf(state, days);
    buckets[bucket]++;
    total += count;
    const key = JSON.stringify([item.scope, item.plugin, item.path, item.name]);
    rows.push({ key, item, name: item.name, source, counts, count, latest, days, state, bucket });
  }
  const byName = (a: UsageRow, b: UsageRow) =>
    a.name.localeCompare(b.name) || a.source.localeCompare(b.source) || a.key.localeCompare(b.key);
  const ranking = rows.filter(row => row.count).sort((a, b) => b.count - a.count || byName(a, b));
  rows.sort((a, b) => {
    const { sort, descending } = filters;
    if ((sort === "latest" || sort === "days") && (!a.latest || !b.latest)) {
      return Number(!a.latest) - Number(!b.latest) || byName(a, b);
    }
    const delta = sort === "source" || sort === "name" ? a[sort].localeCompare(b[sort]) : (a[sort] ?? 0) - (b[sort] ?? 0);
    return (descending ? -delta : delta) || byName(a, b);
  });
  return { rows, ranking, buckets, total, sources: [...sources].sort(), from, until, archived };
}


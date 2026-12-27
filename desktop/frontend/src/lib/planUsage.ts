// Task 287 — provider plan usage formatting (coding plan / token plan quota).
//
// The wire shape and the per-provider endpoints are owned by the Go side
// (desktop/plan_usage.go, ported from cc-switch); this module only names the
// windows, picks display tones, and formats the status bar / overview readout,
// so the surfaces stay pure views.

/** Window display keys; unknown wire keys fall through to their raw name.
 * "yearly" is a token-plan billing period longer than a month (tl2481). */
export const PLAN_USAGE_WINDOW_KEYS = ["five_hour", "weekly", "monthly", "yearly"] as const;

export type PlanUsageWindowView = {
  window: string;
  percent: number | null;
  resetsAt: string;
};

export type PlanUsageResult = {
  supported: boolean;
  provider?: string;
  region?: string;
  windows: PlanUsageWindowView[];
  note: string;
  queriedAt: number;
};

/** Degradation notes the Go side can emit; "" means real windows. */
export type PlanUsageNoteKey =
  | "planUsage.note.noKey"
  | "planUsage.note.authFailed"
  | "planUsage.note.authFailedTpKey"
  | "planUsage.note.unsupported"
  | "planUsage.note.failed";

/** planWindowLabel maps a wire window key to its display key; unknown keys
 * render their raw name so a renamed window is still visible. */
export function planWindowLabelKey(window: string): string {
  switch (window) {
    case "five_hour":
      return "planUsage.window.fiveHour";
    case "weekly":
      return "planUsage.window.weekly";
    case "monthly":
      return "planUsage.window.monthly";
    case "yearly":
      return "planUsage.window.yearly";
    default:
      return window;
  }
}

/**
 * planUsageTone picks the display tone from a used percent: exhausted (>=100)
 * is critical — the 5h-exhausted warning the status bar must show — and >=80
 * is notice (window closing). Anything below is neutral.
 */
export function planUsageTone(percent: number | null | undefined): "critical" | "notice" | undefined {
  if (typeof percent !== "number" || !Number.isFinite(percent)) return undefined;
  if (percent >= 100) return "critical";
  if (percent >= 80) return "notice";
  return undefined;
}

/** Never show a stale cached percentage after a failed poll. The status bar
 * normally shows 5h; a more urgent window always carries its own label. */
export function planUsageReadout(view: PlanUsageResult | null | undefined, failed: boolean) {
  const available = view?.supported && !failed && !view.note;
  const windows = available ? PLAN_USAGE_WINDOW_KEYS.flatMap((key) => {
    const entry = view.windows.find((w) => w.window === key);
    return entry && entry.percent !== null && Number.isFinite(entry.percent) && entry.percent >= 0
      ? [{ ...entry, percent: entry.percent }] : [];
  }) : [];
  const peak = windows.reduce<(typeof windows)[number] | undefined>(
    (best, w) => !best || w.percent > best.percent ? w : best, undefined,
  );
  const primary = planUsageTone(peak?.percent) ? peak : windows.find((w) => w.window === "five_hour") ?? windows[0];
  return { windows, primary };
}

// Do not round across a warning threshold (e.g. 79.9% is not yet 80%).
export function planPercentLabel(percent: number): string {
  const rounded = Math.round(percent);
  return `${planUsageTone(rounded) === planUsageTone(percent) ? rounded : Math.floor(percent)}%`;
}

/**
 * planUsageNoteText maps the Go-side note to user copy. The no-key case reads
 * as setup guidance, never as an error (unsupported providers are hidden
 * upstream of this — the note surfaces only for a configured plan provider).
 * Provider is the optional wire label ("MiMo" …): MiMo token-plan endpoints
 * only accept the dedicated tp- key, so its 401/403 reads as a key-family
 * mismatch (the sk- api key), not a generic invalid key (tl2468).
 */
export function planUsageNoteText(note: string, t: (key: PlanUsageNoteKey) => string, provider?: string): string {
  switch (note) {
    case "":
      return "";
    case "no-key":
      return t("planUsage.note.noKey");
    case "auth-failed":
      if (provider === "MiMo") return t("planUsage.note.authFailedTpKey");
      return t("planUsage.note.authFailed");
    case "unsupported":
      return t("planUsage.note.unsupported");
    default:
      // network / parse / http-<code> / api-error: one honest generic line.
      return t("planUsage.note.failed");
  }
}

/**
 * planExhausted reports whether the five-hour window — the one the fallback
 * model switch (task 242) cares about — is used up. This is the proactive
 * data source: 242's own trigger stays reactive (quota errors), while this
 * readout lets any surface warn before the next request fails.
 */
export function planFiveHourExhausted(view: PlanUsageResult | null | undefined): boolean {
  const five = view?.windows.find((w) => w.window === "five_hour");
  return typeof five?.percent === "number" && Number.isFinite(five.percent) && five.percent >= 100;
}

// cacheTuningEntry — tl2432: the real-desktop-entry bridge between the
// settings snapshot and the live cache budgets / residency policy.
//
// Why this module exists: the only code that pushed the three budgets into
// resourceBudgets lived in app-runtime/useDesktopPreferences.ts — a hook with
// zero production callers (pinned by reachability-baseline.json). The real
// boot path (App.tsx syncDesktopPreferences → DesktopStartupSettings →
// applyDesktopPreferences) and the real save path (SettingsPanel apply →
// reload → onChanged → applyDesktopPreferences) both bypassed it, so the
// settings page happily persisted values the transcript store never saw.
// The Go side was half of the same break: the Task 161 view fields existed
// but no load path populated them.
//
// App.tsx's applyDesktopPreferences calls this with whatever snapshot it
// received (boot snapshot or the refreshed settings view), so "what the
// settings page shows" and "what the store enforces" read one truth. The
// applied state itself stays in resourceBudgets / the transcript store —
// this module only translates a snapshot into a push.

import { applyDesktopCacheTuning, currentResourceBudgetSnapshot } from "./resourceBudgets";
import { getTranscriptStore } from "./transcriptStore";

/** The cache-tuning slice of either settings shape (boot snapshot or the
 * full settings view). All fields optional: an older backend or a nil config
 * reports absent values, which fall back to the shipped defaults. */
export type CacheTuningSettingsShape = {
  experimentalCacheTuning?: boolean;
  maxCachedTabs?: number;
  historyBodyBudgetMb?: number;
  markdownBudgetMb?: number;
  experimentalActiveTabResident?: boolean;
};

/**
 * Pushes the cache-tuning budgets and the residency policy from a settings
 * snapshot into the live store. Safe to call repeatedly: applyDesktopCacheTuning
 * bumps its version only on an actual change, and applyBudgetSnapshot rejects
 * stale versions, so re-publishes are no-ops.
 *
 * Switch off → explicit zeros clear any stale override so the shipped
 * defaults apply (24 tabs / 192 MiB / 256 MiB) — acceptance row 1: off must
 * read the defaults on the live instance, not the saved user values. Switch
 * on → the saved values apply through the existing clamp/reset semantics
 * (0 means "reset this ceiling to the shipped default", undefined means
 * "leave this ceiling untouched" — absent and explicit-zero stay distinct).
 *
 * The residency policy is an independent switch: it flips live here and must
 * not gate or stand in for the budget push above.
 */
export function applyCacheTuningFromSettings(settings: CacheTuningSettingsShape): void {
  if (settings.experimentalCacheTuning) {
    applyDesktopCacheTuning({
      maxCachedTabs: settings.maxCachedTabs,
      historyBodyBudgetMb: settings.historyBodyBudgetMb,
      markdownBudgetMb: settings.markdownBudgetMb,
    });
  } else {
    applyDesktopCacheTuning({ maxCachedTabs: 0, historyBodyBudgetMb: 0, markdownBudgetMb: 0 });
  }
  // tl2311 push path: versioned snapshot; the store rejects out-of-order
  // pushes itself, so an interleaved older save can never overwrite a newer
  // value (acceptance row 2).
  getTranscriptStore().applyBudgetSnapshot(currentResourceBudgetSnapshot());
  getTranscriptStore().setResidentPolicy(Boolean(settings.experimentalActiveTabResident));
}

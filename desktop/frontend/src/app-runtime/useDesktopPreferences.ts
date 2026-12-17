import { useEffect, useMemo, useState } from "react";
import { useCommittedCommand } from "../lib/useCommittedCommand";
import { useCommittedAsyncCommand } from "../lib/useCommittedAsyncCommand";
import { useConfigLoadWarnings } from "../lib/useConfigLoadWarnings";
import { useI18n, useT } from "../lib/i18n";
import { DEFAULT_STATUS_BAR_ITEMS, normalizeStatusBarItems } from "../lib/statusBarItems";
import { hydrateReasoningDisplayMode, setReasoningDisplayPending } from "../lib/reasoningDisplayPreference";
import { markSessionExperienceHydratedFromMirror } from "../lib/sessionExperience";
import { recordFrontendDiagnostic } from "../lib/frontendDiagnosticBridge";
import { setSessionMonitorEnabled } from "../lib/sessionMonitor";
import { setAutoLoadOlderEnabled } from "../lib/autoLoadOlderPreference";
import { setCollabGuidanceMergeEnabled } from "../lib/collabGuidanceMergePreference";
import { getTranscriptStore } from "../lib/transcriptStore";
import { setFeedbackEnabled } from "../lib/feedbackState";
import type { BotRuntimeStatusView } from "../lib/types";
import { app } from "../lib/bridge";
import { applyPreferencesAppearance, layoutStyleFromSnapshot, synchronizeDesktopPreferences, type DesktopPreferencesSnapshot } from "./desktopPreferencesAdapter";
import { sidebarImConnectionsFromBot, sidebarImTopicSourcesFromBot } from "./sidebarImProjection";
import { applyDesktopCacheTuning, currentResourceBudgetSnapshot } from "../lib/resourceBudgets";

export function useDesktopPreferences() {
  const { locale, setPref } = useI18n();
  const t = useT();
  const warnings = useConfigLoadWarnings();
  const [snapshot, setSnapshot] = useState<DesktopPreferencesSnapshot | null>(null);
  const [botRuntime, setBotRuntime] = useState<BotRuntimeStatusView | null>(null);
  const [startupFailed, setStartupFailed] = useState(false);
  const publish = useCommittedCommand((settings: DesktopPreferencesSnapshot, runtime: BotRuntimeStatusView | null) => {
    setPref(applyPreferencesAppearance(settings));
    if ("configWarnings" in settings) warnings.applySnapshot(settings.configWarnings, settings.configWarningsRevision);
    // Task 140: hydrate experiment flags so sidebar feedback/monitor buttons
    // appear without requiring a Settings toggle in the same session.
    setSessionMonitorEnabled(Boolean((settings as { experimentalSessionMonitor?: boolean }).experimentalSessionMonitor));
    setFeedbackEnabled(Boolean((settings as { experimentalFeedback?: boolean }).experimentalFeedback));
    // Fork task 160: hydrate the transcript's scroll-driven history trigger from the
    // same snapshot, so flipping the switch applies without a restart.
    setAutoLoadOlderEnabled(Boolean((settings as { experimentalAutoLoadOlder?: boolean }).experimentalAutoLoadOlder));
    // Task 153: hydrate the guidance shelf's merge-next affordance the same way.
    setCollabGuidanceMergeEnabled(Boolean((settings as { collabGuidanceMerge?: boolean }).collabGuidanceMerge));
    // Task 192: apply the active-tab residency policy from the same snapshot so
    // flipping the switch takes effect without a restart (task 160 pattern);
    // off keeps today's switch-away release exactly as it is.
    getTranscriptStore().setResidentPolicy(Boolean((settings as { experimentalActiveTabResident?: boolean }).experimentalActiveTabResident));
    // Task 161: apply the transcript cache tuning (max resident tab states +
    // the two budgets) during boot, BEFORE the first transcriptStore
    // construction reads the effective ceilings. When the experiment is OFF
    // the user values are ignored entirely — the shipped defaults apply.
    // (Task 191: the settings controls stay visible and editable either way;
    // only the applied effect is gated by this switch.)
    if (Boolean((settings as { experimentalCacheTuning?: boolean }).experimentalCacheTuning)) {
      applyDesktopCacheTuning({
        maxCachedTabs: (settings as { maxCachedTabs?: number }).maxCachedTabs,
        historyBodyBudgetMb: (settings as { historyBodyBudgetMb?: number }).historyBodyBudgetMb,
        markdownBudgetMb: (settings as { markdownBudgetMb?: number }).markdownBudgetMb,
      });
      // tl2311: push the freshly applied snapshot to the live store — ceilings
      // take effect at runtime (in-place shrink of releasable parts, no
      // rebuild, no selection loss); the store rejects stale versions itself.
      getTranscriptStore().applyBudgetSnapshot(currentResourceBudgetSnapshot());
    }
    setSnapshot(settings);
    setBotRuntime(runtime);
    setStartupFailed(false);
  });
  const synchronize = useCommittedAsyncCommand((provided?: DesktopPreferencesSnapshot | null, loadTheme: boolean = false) => ({ provided, publish, loadTheme }), synchronizeDesktopPreferences);
  const failed = useCommittedCommand((error: unknown) => {
    setStartupFailed(true);
    if (!snapshot) {
      // Task 753 (root cause 1): a failed startup sync must not rewrite the
      // persisted tier. The old literal-standard hydrate overwrote the
      // localStorage mirror, so one failed DesktopStartupSettings call
      // physically downgraded a concise user to standard (reasoning panels
      // live-expanding, fold flips, geometry churn) until the next successful
      // snapshot. Mark hydrated from the mirror instead - memory only, the
      // stored preference stays authoritative for the retry.
      markSessionExperienceHydratedFromMirror();
      hydrateReasoningDisplayMode("auto", false);
      recordFrontendDiagnostic("preferences", "hydrate.fallbackMirror");
    }
    console.warn("desktop preferences sync failed", error);
  });
  const reload = useCommittedCommand(async (provided?: DesktopPreferencesSnapshot | null, loadTheme = false) => {
    const result = await synchronize(provided, loadTheme);
    if (result.status === "failed") failed(result.error);
  });
  useEffect(() => {
    setReasoningDisplayPending();
    void reload(undefined, true);
  }, [reload]);
  useEffect(() => { void app.SetTrayLocale(locale).catch(() => {}); }, [locale]);
  const nativeRuntime = typeof window === "undefined" || Boolean(window.runtime);
  const sidebarImConnections = useMemo(() => snapshot ? sidebarImConnectionsFromBot(snapshot.bot, t, botRuntime, nativeRuntime) : [], [snapshot, t, botRuntime, nativeRuntime]);
  const imTopicSources = useMemo(() => snapshot ? sidebarImTopicSourcesFromBot(snapshot.bot, t) : {}, [snapshot, t]);
  return {
    desktopLayoutStyle: layoutStyleFromSnapshot(snapshot?.desktopLayoutStyle),
    startupUpdateChecksEnabled: snapshot ? snapshot.checkUpdates !== false : startupFailed ? true : null,
    // Fork default is "text" while upstream defaults to "icon". Without a snapshot the
    // first paint must match the fork default, or this surface and App.tsx disagree
    // during startup — two sources for one fact is the drift task 38 is about.
    statusBarStyle: !snapshot || snapshot.statusBarStyle === "text" ? "text" as const : "icon" as const,
    statusBarItems: snapshot ? normalizeStatusBarItems(snapshot.statusBarItems) : DEFAULT_STATUS_BAR_ITEMS,
    sidebarImConnections, imTopicSources,
    configLoadWarnings: warnings.configLoadWarnings, reloadConfigWarnings: warnings.reload, dismissConfigWarnings: warnings.dismiss,
    reload,
  };
}

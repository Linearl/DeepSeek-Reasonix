// tl1547 (A1/A3): connection display names and per-model display names used to
// resolve only inside the settings panel (providerViewLabel → providerLabel.ts
// contract), while the session header trigger, the sidebar row hover and the
// model switcher kept rendering raw routing refs (`deepseek/deepseek-v4-flash`)
// — a user renaming a connection to 「我的DeepSeek」 then saw two names for the
// same thing on one screen.
//
// This module is the display-name seam for every surface that holds a model
// REF instead of a provider view: it keeps a tiny registry fed from the model
// catalog (ModelInfo.providerLabel = the connection's display label,
// ModelInfo.displayName = the per-model display name), and resolves
//
//   provider segment → registry > providerDefaultLabel (built-ins) > raw name
//   model segment    → registry (ref) > raw model id
//
// The registry is display-only: routing identity (provider.name, refs) is
// never rewritten, mirroring the providerLabel.ts contract comment. Surfaces
// without a catalog response yet degrade to providerDefaultLabel — a built-in
// label, never a regression to a raw id where one was already shown.

import { providerDefaultLabel } from "./providerLabel";

export interface ModelRefLabelInput {
  provider?: string;
  /** The connection's display label (settings displayName), backend-stamped. */
  providerLabel?: string;
  ref?: string;
  /** The per-model display name (model-level override), backend-stamped. */
  displayName?: string;
  model?: string;
}

const connectionLabels = new Map<string, string>();
const modelDisplayNames = new Map<string, string>();
// tl1925 C3: reverse indices for bare model IDs (when Go sends entry.Model
// without "provider/") and multi-connection ambiguity detection.
const bareModelToUniqueRef = new Map<string, string | null>();
const shortNameProviders = new Map<string, Set<string>>();

/** Split a model ref at its FIRST slash only (preserving multi-slash IDs such
 *  as `openrouter/anthropic/claude-sonnet-4` → provider="openrouter",
 *  model="anthropic/claude-sonnet-4"). Never uses `.split("/").pop()`. */
export function parseModelRef(ref: string): { provider: string; model: string } {
  const trimmed = ref.trim();
  if (!trimmed) return { provider: "", model: "" };
  const slash = trimmed.indexOf("/");
  if (slash <= 0) return { provider: "", model: trimmed };
  return { provider: trimmed.slice(0, slash), model: trimmed.slice(slash + 1) };
}

/** Feed the registry from a model catalog snapshot. The snapshot is the whole
 *  truth: entries for connections/models that no longer appear in it are
 *  dropped (tl1654r2), so a deleted or disabled connection's display label
 *  cannot keep surfacing through stale refs (session/branch model refs that
 *  still point at it) after the config no longer lists the provider.
 *  Display labels only; the map stays tiny (one entry per ref). */
export function registerModelRefLabels(models: ModelRefLabelInput[]): void {
  const nextConnections = new Map<string, string>();
  const nextDisplayNames = new Map<string, string>();
  const nextBareToRef = new Map<string, string | null>();
  const nextShortProviders = new Map<string, Set<string>>();
  for (const m of models) {
    const provider = m.provider?.trim();
    const providerLabel = m.providerLabel?.trim();
    if (provider && providerLabel) nextConnections.set(provider, providerLabel);
    const ref = m.ref?.trim();
    const displayName = m.displayName?.trim();
    if (ref && displayName) nextDisplayNames.set(ref, displayName);
    const parsed = ref ? parseModelRef(ref) : { provider: provider ?? "", model: m.model?.trim() ?? "" };
    const bareModel = (m.model?.trim() || parsed.model).trim();
    const effectiveProvider = provider || parsed.provider;
    if (bareModel && ref) {
      if (!nextBareToRef.has(bareModel)) nextBareToRef.set(bareModel, ref);
      else if (nextBareToRef.get(bareModel) !== ref) nextBareToRef.set(bareModel, null);
    }
    const shortLabel = displayName || bareModel;
    if (shortLabel && effectiveProvider) {
      let set = nextShortProviders.get(shortLabel);
      if (!set) {
        set = new Set<string>();
        nextShortProviders.set(shortLabel, set);
      }
      set.add(effectiveProvider);
    }
  }
  connectionLabels.clear();
  for (const [provider, label] of nextConnections) connectionLabels.set(provider, label);
  modelDisplayNames.clear();
  for (const [ref, displayName] of nextDisplayNames) modelDisplayNames.set(ref, displayName);
  bareModelToUniqueRef.clear();
  for (const [bare, ref] of nextBareToRef) bareModelToUniqueRef.set(bare, ref);
  shortNameProviders.clear();
  for (const [short, set] of nextShortProviders) shortNameProviders.set(short, set);
}

/** The label a user-facing surface shows for one connection: its registry
 *  display name when the catalog has one, else the providerLabel.ts default
 *  ladder (built-in vendor label > raw name). */
export function providerConnectionLabel(provider: string): string {
  const name = provider.trim();
  if (!name) return "";
  return connectionLabels.get(name) || providerDefaultLabel(name);
}

/**
 * Tier C1 — Full display form (`{connectionDisplayName}/{modelDisplayNameOrId}`).
 * Used on cross-connection surfaces without an enclosing provider header
 * (sidebar hover, tab hover card, subagent cards/capsules/badges, usage stats
 * tooltips/cards, web-search override hint).
 */
export function formatModelRefFull(ref: string): string {
  const trimmed = ref.trim();
  if (!trimmed) return "";
  const slash = trimmed.indexOf("/");
  if (slash <= 0) {
    const direct = modelDisplayNames.get(trimmed);
    if (direct) return direct;
    const uniqueRef = bareModelToUniqueRef.get(trimmed);
    return (uniqueRef ? modelDisplayNames.get(uniqueRef) : undefined) || trimmed;
  }
  const provider = providerConnectionLabel(trimmed.slice(0, slash));
  const model = trimmed.slice(slash + 1);
  const modelName = modelDisplayNames.get(trimmed) || model;
  return `${provider}/${modelName}`;
}

/** Alias kept for backward compatibility (tl1547 → tl1925 Tier C1). */
export function modelRefDisplayLabel(ref: string): string {
  return formatModelRefFull(ref);
}

/**
 * Tier C2 — Grouped short name form (`{modelDisplayNameOrId}`).
 * Used where the provider/connection is already shown as a group header or
 * sibling column (ModelSwitcher list items, Settings ModelPicker items,
 * ProviderModelsEditor rows, UsageStatsPanel model column, HeartbeatTaskEditor,
 * SubagentsPanel inherited hint). Preserves multi-slash model IDs intact.
 */
export function formatModelNameOnly(ref: string, fallbackDisplayName?: string): string {
  const trimmed = ref.trim();
  if (!trimmed) return "";
  const explicit = fallbackDisplayName?.trim();
  if (explicit) return explicit;
  const direct = modelDisplayNames.get(trimmed);
  if (direct) return direct;
  const { provider, model } = parseModelRef(trimmed);
  if (!provider) {
    const uniqueRef = bareModelToUniqueRef.get(model);
    if (uniqueRef) {
      const registered = modelDisplayNames.get(uniqueRef);
      if (registered) return registered;
    }
    return model;
  }
  return model;
}

export interface CompactModelTriggerOptions {
  /** Active catalog entry when known (e.g. `ModelSwitcher`'s `current` model). */
  currentModel?: ModelRefLabelInput | null;
  /** Visible catalog slice for multi-connection disambiguation; falls back to registry. */
  catalog?: readonly ModelRefLabelInput[];
  /** When true (default), prepends `{connectionLabel}/` if ≥2 providers expose the same short name. */
  disambiguate?: boolean;
}

const PLANNER_SEPARATOR = " + planner ";

function splitPlannerSuffix(label: string): { main: string; planner: string } {
  const idx = label.indexOf(PLANNER_SEPARATOR);
  if (idx < 0) return { main: label.trim(), planner: "" };
  return {
    main: label.slice(0, idx).trim(),
    planner: label.slice(idx + PLANNER_SEPARATOR.length).trim(),
  };
}

function providerCountForShortName(
  shortName: string,
  catalog?: readonly ModelRefLabelInput[],
): number {
  if (catalog && catalog.length > 0) {
    const providers = new Set<string>();
    for (const item of catalog) {
      const ref = item.ref?.trim() ?? "";
      const parsed = ref ? parseModelRef(ref) : { provider: item.provider?.trim() ?? "", model: item.model?.trim() ?? "" };
      const provider = item.provider?.trim() || parsed.provider;
      const candidateShort = item.displayName?.trim() || (ref ? formatModelNameOnly(ref) : item.model?.trim() || parsed.model);
      if (provider && candidateShort === shortName) providers.add(provider);
    }
    return providers.size;
  }
  return shortNameProviders.get(shortName)?.size ?? 0;
}

/**
 * Tier C3 — Compact trigger form for `ModelSwitcher` and collapsed `ModelPicker`.
 * Resolves per-model `displayName` even when the trigger receives a bare
 * `entry.Model` (tl1925 I3-1), preserves `" + planner X"` suffixes, and
 * automatically adds `{connectionLabel}/` only when the same model name exists
 * across multiple configured connections.
 */
export function formatModelCompactTrigger(
  refOrLabel: string,
  options?: CompactModelTriggerOptions,
): string {
  const trimmed = refOrLabel.trim();
  if (!trimmed) return "";
  const { main, planner } = splitPlannerSuffix(trimmed);
  const cur = options?.currentModel ?? null;
  const curMatches = Boolean(
    cur && (
      (cur.ref && cur.ref.trim() === main) ||
      (cur.model && cur.model.trim() === main)
    ),
  );
  let provider = "";
  let providerLabel = "";
  let shortName = "";
  if (curMatches && cur) {
    const ref = cur.ref?.trim() || main;
    const parsed = parseModelRef(ref);
    provider = cur.provider?.trim() || parsed.provider;
    providerLabel = cur.providerLabel?.trim() || (provider ? providerConnectionLabel(provider) : "");
    shortName = cur.displayName?.trim() || formatModelNameOnly(ref);
  } else {
    const parsed = parseModelRef(main);
    if (parsed.provider) {
      provider = parsed.provider;
      providerLabel = providerConnectionLabel(provider);
      shortName = formatModelNameOnly(main);
    } else {
      const uniqueRef = bareModelToUniqueRef.get(main);
      if (uniqueRef) {
        const up = parseModelRef(uniqueRef);
        provider = up.provider;
        providerLabel = provider ? providerConnectionLabel(provider) : "";
        shortName = formatModelNameOnly(uniqueRef);
      } else {
        shortName = formatModelNameOnly(main);
      }
    }
  }
  const needsDisambiguation =
    options?.disambiguate !== false &&
    Boolean(providerLabel) &&
    providerCountForShortName(shortName, options?.catalog) > 1;
  const mainFormatted = needsDisambiguation ? `${providerLabel}/${shortName}` : shortName;
  if (!planner) return mainFormatted;
  return `${mainFormatted}${PLANNER_SEPARATOR}${formatModelNameOnly(planner)}`;
}

/**
 * Tooltip / aria-label builder for `ModelSwitcher` trigger: shows full
 * `{connectionLabel}/{modelName}` without ever duplicating the connection name
 * when `label` already contains it (tl1925 I3-1).
 */
export function formatModelTriggerTooltip(
  refOrLabel: string,
  options?: { currentModel?: ModelRefLabelInput | null; detailLabel?: string },
): string {
  const trimmed = refOrLabel.trim();
  const detailLabel = options?.detailLabel?.trim() ?? "";
  if (!trimmed) return detailLabel;
  const { main, planner } = splitPlannerSuffix(trimmed);
  const cur = options?.currentModel ?? null;
  const curProvider = cur
    ? (cur.providerLabel?.trim() || (cur.provider ? providerConnectionLabel(cur.provider) : ""))
    : "";
  const curMatches = Boolean(
    cur && (
      (cur.ref && cur.ref.trim() === main) ||
      (cur.model && cur.model.trim() === main)
    ),
  );
  let base: string;
  if (curMatches && cur) {
    const ref = cur.ref?.trim() || main;
    const shortName = cur.displayName?.trim() || formatModelNameOnly(ref);
    base = curProvider ? `${curProvider}/${shortName}` : shortName;
    if (planner) base = `${base}${PLANNER_SEPARATOR}${formatModelNameOnly(planner)}`;
    return [base, detailLabel].filter(Boolean).join(" · ");
  }
  base = formatModelRefFull(main);
  if (planner) base = `${base}${PLANNER_SEPARATOR}${formatModelNameOnly(planner)}`;
  // tl1975: no provider suffix here. `cur` and `main` are different models in
  // this branch, so `cur`'s connection label belongs to another model —
  // appending it produced misleading tooltips like "glm-5.4 · MiMo TP" in the
  // cross-tab window before the per-tab catalog refresh lands.
  return [base, detailLabel].filter(Boolean).join(" · ");
}

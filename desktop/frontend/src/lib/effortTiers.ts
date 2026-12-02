// Task 254 (user ruling on task 251) offered four honest tiers while the
// kernel accepted the full eight-level wire set. tl1538 widens the advertised
// presets to the seven-tier union of the OpenAI/Anthropic documented
// vocabularies (none|minimal|low|medium|high|xhigh|max): minimal/xhigh/max are
// honest tiers for the OpenAI family now, no longer universal aliases. The
// only vocabulary where they remain aliases is MiMo's — its 8-level wire set
// folds through the backend's normalizeMimoEffort (untouched), and the
// display-side fold below stays gated on the backend's MiMo identity mark so
// an honest anthropic-family xhigh/max is never rewritten.

/** The seven honest tiers the settings pickers advertise (tl1538). */
export const EFFORT_PRESETS: readonly string[] = ["none", "minimal", "low", "medium", "high", "xhigh", "max"];

/**
 * Canonical effort level ordering (tl1925 I4-3):
 *  - Normalizes case/whitespace, deduplicates, and drops empty values.
 *  - Levels belonging to `EFFORT_PRESETS` are ordered ascending by intensity
 *    (`none < minimal < low < medium < high < xhigh < max`), never by click order.
 *  - Non-preset custom levels (e.g. `adaptive`, `enabled`, `disabled`) retain
 *    their relative order after presets.
 *  - If `"auto"` is present and not excluded, it stays first.
 */
export function sortEffortLevels(
  levels: readonly string[],
  options?: { excludeAuto?: boolean },
): string[] {
  const seen = new Set<string>();
  let hasAuto = false;
  const presets = new Set<string>();
  const custom: string[] = [];
  for (const raw of levels) {
    const level = raw.toLowerCase().trim();
    if (!level || seen.has(level)) continue;
    seen.add(level);
    if (level === "auto") {
      if (!options?.excludeAuto) hasAuto = true;
      continue;
    }
    if (EFFORT_PRESETS.includes(level)) {
      presets.add(level);
    } else {
      custom.push(level);
    }
  }
  const orderedPresets = EFFORT_PRESETS.filter((tier) => presets.has(tier));
  return hasAuto ? ["auto", ...orderedPresets, ...custom] : [...orderedPresets, ...custom];
}

/** Fold a stored /effort level onto the MiMo alias tiers. Aliases keep
 * working on the wire; the picker shows the tier they mean. Unknown values are
 * returned as-is so a hand-edited level is never silently rewritten. */
export function normalizeEffortForMenu(level: string | undefined): string {
  switch ((level ?? "").trim()) {
    case "minimal":
      return "low";
    case "xhigh":
    case "max":
    case "ultra":
      return "high";
    default:
      return level ?? "";
  }
}

/** Fold an option list onto the composer effort menu (task 301), ONLY when the
 * backend marked the entry as MiMo (EffortInfo.aliasFold, task effortfix2 /
 * A-line P2).
 *
 * The trigger is the provider/protocol IDENTITY, not a vocabulary shape:
 * task 301 folded every vocabulary unconditionally; task 331's first fix
 * sniffed the words (minimal|xhigh|ultra) and mis-folded the honest anthropic
 * family set [low,medium,high,xhigh,max] ("xhigh" is not MiMo-exclusive),
 * dropping its honest max. Now `aliasFold=false` (every non-MiMo family, and
 * any config-declared supported_efforts) passes the list through byte-for-byte;
 * when the backend DID mark MiMo, the shape check below stays as a second
 * line of defense against a mis-mark, never as an independent trigger. */
export function foldEffortMenu(levels: readonly string[], aliasFold = false): string[] {
  if (!aliasFold || !isMiMoEffortVocabulary(levels)) return [...levels];
  const folded = [...new Set(levels.map((level) => normalizeEffortForMenu(level)))];
  return [
    ...EFFORT_PRESETS.filter((tier) => folded.includes(tier)),
    ...folded.filter((level) => level !== "auto" && !EFFORT_PRESETS.includes(level)),
  ];
}

// The vocabulary shape (both MiMo-exclusive words present) — kept as a
// defensive second condition behind the identity flag, exported for tests and
// for foldEffortCurrent's shared rule.
export function isMiMoEffortVocabulary(levels: readonly string[]): boolean {
  return levels.includes("minimal") && levels.includes("ultra");
}

/** Fold the CURRENT level by the same identity rule as the menu: only for a
 * backend-marked MiMo entry (so deepseek current=max displays max, while MiMo
 * current=xhigh displays high). */
export function foldEffortCurrent(levels: readonly string[], current: string, aliasFold = false): string {
  if (!aliasFold || !isMiMoEffortVocabulary(levels)) return current || "auto";
  return normalizeEffortForMenu(current) || "auto";
}

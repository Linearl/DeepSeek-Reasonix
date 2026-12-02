import { formatDurationLabel } from "./durationFormat";
import { t as defaultT, type Translator } from "./i18n";

// tl1924: unified through formatDurationLabel (three-locale, zero bare English).
export function formatGoalWorkTime(
  durationMs: number | undefined,
  translator: Translator = defaultT,
): string {
  if (!Number.isFinite(durationMs) || (durationMs ?? 0) <= 0) {
    return formatDurationLabel(0, translator);
  }
  const totalSeconds = Math.max(1, Math.round((durationMs ?? 0) / 1000));
  return formatDurationLabel(totalSeconds, translator);
}

import { memo } from "react";
import { WandSparkles } from "lucide-react";
import { useT } from "../lib/i18n";
import { skillActivationName } from "../lib/tools";
import type { Item } from "../lib/useController";

type ToolItem = Extract<Item, { kind: "tool" }>;

const SKILL_ERROR_MAX_CHARS = 120;

function conciseSkillError(error?: string): string {
  if (!error) return "";
  const firstLine = error.replace(/\r\n/g, "\n").trim().replace(/^error:\s*/i, "").split("\n")[0]?.trim() ?? "";
  if (firstLine.length <= SKILL_ERROR_MAX_CHARS) return firstLine;
  return `${firstLine.slice(0, SKILL_ERROR_MAX_CHARS - 1)}…`;
}

// tl1947: dedicated flat, non-expandable visual identity for `run_skill`
// activations (claudette PR #777 reference), separated from SUBAGENT_TOOLS so
// skill activations read as prominent skill-activation markers rather than
// collapsible subagent cards.
export const SkillActivationRow = memo(function SkillActivationRow({
  item,
  inline = false,
}: {
  item: ToolItem;
  inline?: boolean;
}) {
  const t = useT();
  const skillName = skillActivationName(item, t("tool.skillFallbackName"));
  const statusLabel = item.status === "running"
    ? t("tool.skillActivating")
    : item.status === "error"
      ? t("tool.skillFailed")
      : item.status === "stopped"
        ? t("tool.skillStopped")
        : t("tool.skillActivated");
  const errorSummary = item.status === "error" ? conciseSkillError(item.error) : "";

  return (
    <div
      className={`skill-activation skill-activation--${item.status}${inline ? " skill-activation--inline" : ""}`}
      data-entrance={item.id}
      data-tool-kind="skill-activation"
      data-status={item.status}
      data-transcript-layout-variant="tool-collapsed"
      role="status"
      aria-label={`${skillName} ${statusLabel}`}
    >
      <WandSparkles className="skill-activation__icon" size={14} strokeWidth={1.9} aria-hidden="true" />
      <span className="skill-activation__name">{skillName}</span>
      <span className="skill-activation__status">{statusLabel}</span>
      {errorSummary && <span className="skill-activation__error" title={item.error}>{errorSummary}</span>}
    </div>
  );
});

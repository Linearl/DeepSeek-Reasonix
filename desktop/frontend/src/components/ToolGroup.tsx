import { memo, useEffect, useRef, useState } from "react";
import { ChevronRight } from "lucide-react";
import { useT } from "../lib/i18n";
import { useCollapseAnimation } from "../lib/useCollapseAnimation";
import type { Item } from "../lib/useController";
import { ToolCard } from "./ToolCard";
import { useTranscriptUserResizeIntent } from "./TranscriptLayoutIntentContext";
import { useWorkProcessPresentation } from "../lib/sessionExperience";

type ToolItem = Extract<Item, { kind: "tool" }>;

// tl1943：toolGroupKind/ToolGroupKind 下沉到 lib/toolGroupKind.ts（纯判定逻辑
// 归位内核库，解除 transcriptRows 对本组件的反向依赖）。这里 re-export 保持
// 既有消费面（含测试）不变。
import type { ToolGroupKind } from "../lib/toolGroupKind";
export { toolGroupKind } from "../lib/toolGroupKind";
export type { ToolGroupKind };

function count(items: ToolItem[], names: readonly string[]): number {
  return items.filter((item) => names.includes(item.name)).length;
}

function titleFor(t: ReturnType<typeof useT>): string {
  return t("creation.toolGroup.shell");
}

function groupSummary(items: ToolItem[], t: ReturnType<typeof useT>): string {
  const parts: string[] = [];
  const commandCount = count(items, ["bash"]);
  const checkCount = count(items, ["bash_output", "wait", "waitJob"]);
  const stopCount = count(items, ["kill_shell"]);
  const otherCount = items.length - commandCount - checkCount - stopCount;
  if (commandCount > 0) parts.push(t("creation.toolStat.command", { n: commandCount }));
  if (checkCount > 0) parts.push(t("creation.toolStat.check", { n: checkCount }));
  if (stopCount > 0) parts.push(t("creation.toolStat.stop", { n: stopCount }));
  if (otherCount > 0) parts.push(t("creation.toolStat.other", { n: otherCount }));
  return parts.join(", ");
}

function titleCaseName(name: string): string {
  return name
    .replace(/[-_]+/g, " ")
    .split(" ")
    .filter(Boolean)
    .map((part) => part.slice(0, 1).toUpperCase() + part.slice(1))
    .join(" ");
}

function toolDisplayName(name: string): string {
  switch (name) {
    case "read_file": return "Read";
    case "ls": return "List";
    case "web_fetch": return "Web Fetch";
    case "web_search": return "Search";
    case "code_index": return "Code Index";
    case "write_file": return "Write";
    case "edit_file": return "Edit";
    case "multi_edit": return "Multi Edit";
    case "move_file": return "Move";
    case "bash": return "Shell";
    case "bash_output": return "Shell Output";
    case "kill_shell": return "Kill Shell";
    case "wait":
    case "waitJob": return "Wait";
    case "use_capability": return "MCP";
    default: return titleCaseName(name);
  }
}

export const ToolGroup = memo(function ToolGroup({
  kind,
  items,
  subcalls,
  tabId,
}: {
  kind: ToolGroupKind;
  items: ToolItem[];
  subcalls: ReadonlyMap<string, ToolItem[]>;
  tabId?: string;
}) {
  const t = useT();
  const beginUserResize = useTranscriptUserResizeIntent();
  const presentation = useWorkProcessPresentation();
  const [open, setOpen] = useState(presentation.keepExpandedAfterCompletion);
  const previousExperience = useRef(presentation.experience);
  useEffect(() => {
    if (previousExperience.current === presentation.experience) return;
    previousExperience.current = presentation.experience;
    setOpen(presentation.keepExpandedAfterCompletion);
  }, [presentation.experience, presentation.keepExpandedAfterCompletion]);
  const bodyRef = useRef<HTMLDivElement>(null);
  useCollapseAnimation(bodyRef, open);

  if (items.length === 0) return null;

  return (
    <div
      className={`tool-group tool-group--${kind}${open ? " tool-group--open" : ""}`}
      data-kind={kind}
      data-entrance={items[0]?.id}
      data-transcript-layout-variant={open ? "tool-group-expanded" : "tool-group-collapsed"}
    >
      <button type="button" className="tool-group__head" onClick={() => { beginUserResize(); setOpen((value) => !value); }} aria-expanded={open}>
        <span className="tool-group__title">{titleFor(t)}</span>
        <span className="tool-group__summary">{groupSummary(items, t)}</span>
        <ChevronRight className={`tool-group__chevron${open ? " tool-group__chevron--open" : ""}`} size={12} />
      </button>
      <div ref={bodyRef} className="tool-group__body">
        {items.map((item) => (
          <ToolCard key={item.id} item={item} subcalls={subcalls.get(item.id)} tabId={tabId} displayName={toolDisplayName(item.name)} />
        ))}
      </div>
    </div>
  );
});

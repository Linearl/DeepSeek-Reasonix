import { memo, useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { useT } from "../lib/i18n";
import { useCollapseAnimation } from "../lib/useCollapseAnimation";
import type { Item } from "../lib/useController";
import { ToolCard } from "./ToolCard";
import { useTranscriptUserResizeIntent } from "./TranscriptLayoutIntentContext";
import { useWorkProcessPresentation } from "../lib/sessionExperience";
import { resolveViewedImagePath } from "../lib/viewedImage";
import { ViewedImageLazy } from "./ViewedImageLazy";

type ToolItem = Extract<Item, { kind: "tool" }>;

type ReadOnlyBatchProps = {
  items: ToolItem[];
  subcalls: ReadonlyMap<string, ToolItem[]>;
  tabId?: string;
};

export const ReadOnlyBatch = memo(function ReadOnlyBatch({ items, subcalls, tabId }: ReadOnlyBatchProps) {
  const t = useT();
  const beginUserResize = useTranscriptUserResizeIntent();
  const presentation = useWorkProcessPresentation();
  const [open, setOpen] = useState(presentation.keepExpandedAfterCompletion);
  const userOverridden = useRef(false);
  const previousExperience = useRef(presentation.experience);
  useEffect(() => {
    if (previousExperience.current === presentation.experience) return;
    previousExperience.current = presentation.experience;
    userOverridden.current = false;
    setOpen(presentation.keepExpandedAfterCompletion);
  }, [presentation.experience, presentation.keepExpandedAfterCompletion]);
  const bodyRef = useRef<HTMLDivElement>(null);
  useCollapseAnimation(bodyRef, open);

  const readCount = items.filter((it) => it.name === "read_file" || it.name === "ls").length;
  const searchCount = items.filter((it) => it.name === "grep" || it.name === "glob" || it.name === "web_fetch").length;

  const parts: string[] = [];
  if (readCount > 0) parts.push(t("tool.readCount", { n: readCount }));
  if (searchCount > 0) parts.push(t("tool.searchCount", { n: searchCount }));
  const otherCount = items.length - readCount - searchCount;
  if (otherCount > 0) parts.push(t("tool.otherReadCount", { n: otherCount }));
  const label = parts.join(" · ");

  if (!label || items.length === 0) return null;

  return (
    <div
      className={`readonly-batch${open ? " readonly-batch--open" : ""}`}
      data-entrance={items[0]?.id}
      data-transcript-layout-variant={open ? "tool-batch-expanded" : "tool-batch-collapsed"}
    >
      <button type="button" className="reasoning__head" onClick={() => { beginUserResize(); userOverridden.current = true; setOpen((v) => !v); }} aria-expanded={open}>
        <ChevronRight className={`reasoning__chevron${open ? " reasoning__chevron--open" : ""}`} size={12} />
        <span className="readonly-batch__label">{label}</span>
      </button>
      <div ref={bodyRef} className="readonly-batch__body">
        {(() => {
          const content: ReactNode[] = [];
          for (let index = 0; index < items.length;) {
            const item = items[index];
            const path = item.status === "done" ? resolveViewedImagePath(item.name, item.args) : "";
            if (path) {
              const paths = [path];
              let end = index + 1;
              while (end < items.length && items[end].status === "done") {
                const nextPath = resolveViewedImagePath(items[end].name, items[end].args);
                if (!nextPath) break;
                paths.push(nextPath);
                end++;
              }
              content.push(<section className="tool__viewed-images" key={`viewed-${item.id}`}>
                <div className="tool__viewed-images-title">{t("tool.viewedImages", { n: paths.length })}</div>
                <ViewedImageLazy paths={paths} tabId={tabId} />
                <details className="tool__viewed-image-details">
                  <summary>{t("tool.viewedImageDetails")}</summary>
                  {items.slice(index, end).map((imageTool) => <ToolCard key={imageTool.id} item={imageTool} subcalls={subcalls.get(imageTool.id)} tabId={tabId} hideViewedImage />)}
                </details>
              </section>);
              index = end;
              continue;
            }
            content.push(<ToolCard key={item.id} item={item} subcalls={subcalls.get(item.id)} tabId={tabId} />);
            index++;
          }
          return content;
        })()}
      </div>
    </div>
  );
});

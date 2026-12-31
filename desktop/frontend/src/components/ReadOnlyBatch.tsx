import { memo, useEffect, useRef, useState } from "react";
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

  // tl2320 r3: one shared parser for direct view_image and proxied use_capability→view_image.
  const imagePaths = items.map((item) => item.status === "done" ? resolveViewedImagePath(item.name, item.args, item) : "");
  const viewedImageItems = items.filter((_, index) => imagePaths[index]);
  const viewedImagePaths = imagePaths.filter(Boolean);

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
      {!open && viewedImagePaths.length > 0 && <section className="tool__viewed-images" data-viewed-image-batch="collapsed">
        <div className="tool__viewed-images-title">{t("tool.viewedImages", { n: viewedImagePaths.length })}</div>
        <ViewedImageLazy paths={viewedImagePaths} tabId={tabId} />
        <details className="tool__viewed-image-details">
          <summary>{t("tool.viewedImageDetails")}</summary>
          {viewedImageItems.map((imageTool) => <ToolCard key={imageTool.id} item={imageTool} subcalls={subcalls.get(imageTool.id)} tabId={tabId} hideViewedImage />)}
        </details>
      </section>}
      {!open && items.filter((item) => item.status === "error").map((item) => (
        <ToolCard key={item.id} item={item} subcalls={subcalls.get(item.id)} tabId={tabId} />
      ))}
      <div ref={bodyRef} className="readonly-batch__body">
        {items.map((item, index) => {
          // Keep ordinary cards mounted across folds. Only the gallery and errors move outside.
          if (!open && (item.status === "error" || imagePaths[index])) return null;
          return <ToolCard key={item.id} item={item} subcalls={subcalls.get(item.id)} tabId={tabId} />;
        })}
      </div>
    </div>
  );
});

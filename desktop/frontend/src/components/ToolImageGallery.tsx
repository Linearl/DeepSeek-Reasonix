import { useEffect, useMemo, useState } from "react";
import { app } from "../lib/bridge";
import { reportFrontendLog } from "../lib/frontendLog";
import { useT } from "../lib/i18n";
import type { ToolItem } from "../lib/transcriptRows";
import type { Item } from "../lib/useController";
import { resolveToolImages, type ToolImages } from "../lib/viewedImage";
import { ViewedImageLazy } from "./ViewedImageLazy";

type ImageGroup = { generated: string[]; viewed: string[]; tools: Set<ToolItem>; missing: ToolItem[] };

// A closed fold owns the previews in place of its unmounted rows. Only archived
// image tools without a usable path need a lookup, scoped to the mounted tab and snapshot.
export function useCollapsedToolImages(items: readonly Item[] | undefined, tabId?: string) {
  const [restored, setRestored] = useState<{ tabId: string; paths: Map<ToolItem, string[]> }>();
  const group = useMemo(() => {
    if (!items) return;
    let result: ImageGroup | undefined;
    for (const item of items) {
      if (item.kind !== "tool") continue;
      const images = resolveToolImages(item);
      if (!images) continue;
      const stored = restored?.tabId === tabId ? restored?.paths.get(item) : undefined;
      const paths = images.paths.length ? images.paths : stored;
      const missing = !paths && item.dataArchived && tabId;
      if (!paths?.length && !missing) continue;
      result ??= { generated: [], viewed: [], tools: new Set<ToolItem>(), missing: [] };
      if (missing) result.missing.push(item);
      if (paths?.length) {
        result.tools.add(item);
        result[images.kind].push(...paths);
      }
    }
    return result;
  }, [items, restored, tabId]);

  useEffect(() => {
    if (!tabId || !group?.missing.length) return;
    let cancelled = false;
    const paths = new Map(restored?.tabId === tabId ? restored.paths : undefined);
    void Promise.all(group.missing.map(async (item) => {
      try {
        const data = await app.ToolResultForTab(tabId, item.id);
        if (cancelled) return;
        if (data && typeof data.args === "string") {
          paths.set(item, resolveToolImages(item, data)?.paths ?? []);
          return;
        }
      } catch {
        if (cancelled) return;
      }
      paths.set(item, []);
      reportFrontendLog("tool_images", "archived preview unavailable", `tab=${tabId} tool=${item.id}`, "warn");
    })).then(() => {
      if (!cancelled) setRestored({ tabId, paths });
    });
    return () => { cancelled = true; };
  }, [group, restored, tabId]);

  return group?.tools.size ? group : undefined;
}

export function ToolImageGallery({ kind, paths, tabId }: ToolImages & { tabId?: string }) {
  const t = useT();
  const generated = kind === "generated";
  return <div className={generated ? "tool__viewed-images tool__generated-images" : "tool__viewed-images"}>
    <div className="tool__viewed-images-title">{t(generated ? "tool.generatedImages" : "tool.viewedImages", { n: paths.length })}</div>
    <ViewedImageLazy paths={paths} tabId={tabId} />
  </div>;
}

export function CollapsedToolImages({ group, tabId }: { group: ImageGroup; tabId?: string }) {
  return <>
    {group.generated.length > 0 && <ToolImageGallery kind="generated" paths={group.generated} tabId={tabId} />}
    {group.viewed.length > 0 && <ToolImageGallery kind="viewed" paths={group.viewed} tabId={tabId} />}
  </>;
}

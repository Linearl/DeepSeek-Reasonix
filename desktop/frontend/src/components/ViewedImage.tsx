import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { app } from "../lib/bridge";
import { useT } from "../lib/i18n";

const ImageViewer = lazy(() => import("./ImageViewer").then((module) => ({ default: module.ImageViewer })));

/** Inline previews for exact workspace-relative paths passed to view_image. */
export function ViewedImage({ paths, tabId }: { paths: string[]; tabId?: string }) {
  const t = useT();
  const [images, setImages] = useState<Array<{ path: string; url: string; failed: boolean; attempt: number }>>([]);
  const [active, setActive] = useState<number | null>(null);
  const [showAll, setShowAll] = useState(false);
  const requestGeneration = useRef(0);
  useEffect(() => {
    let live = true;
    requestGeneration.current++;
    setImages(paths.map((path) => ({ path, url: "", failed: !tabId, attempt: 0 })));
    if (!tabId) return () => { live = false; };
    paths.forEach((path, index) => {
      void app.ReadFileForTab(tabId, path).then((preview) => {
        if (!live) return;
        setImages((current) => current.map((image, i) => i === index
          ? { ...image, url: preview.kind === "image" && preview.url && !preview.err ? preview.url : "", failed: !(preview.kind === "image" && preview.url && !preview.err) }
          : image));
      }).catch(() => {
        if (live) setImages((current) => current.map((image, i) => i === index ? { ...image, failed: true } : image));
      });
    });
    return () => { live = false; };
  }, [paths.join("\0"), tabId]);
  const retry = useCallback((index: number) => {
    const image = images[index];
    if (!tabId || !image) return;
    const generation = requestGeneration.current;
    const requestedPath = image.path;
    const isCurrent = () => requestGeneration.current === generation && paths[index] === requestedPath;
    setImages((current) => current.map((entry, i) => i === index ? { ...entry, failed: false, attempt: entry.attempt + 1 } : entry));
    void app.ReadFileForTab(tabId, image.path).then((preview) => { if (isCurrent()) setImages((current) => current.map((entry, i) => i === index
      ? { ...entry, url: preview.kind === "image" && preview.url && !preview.err ? preview.url : "", failed: !(preview.kind === "image" && preview.url && !preview.err) }
      : entry)); }).catch(() => { if (isCurrent()) setImages((current) => current.map((entry, i) => i === index ? { ...entry, failed: true } : entry)); });
  }, [images, paths, tabId]);
  const activeImage = active === null ? undefined : images[active];
  return <>
    <div className="tool__viewed-image-grid" data-viewed-image="true">
      {images.slice(0, showAll ? images.length : 4).map((image, index) => {
        const name = image.path.split(/[\\/]/).filter(Boolean).pop() || image.path;
        return <div className="tool__viewed-image" key={`${image.path}:${index}`}>
          {image.url ? <button className="tool__viewed-image-button" type="button" onClick={() => setActive(index)} aria-label={t("imageViewer.clickToPreview")}>
            <img src={image.url} alt={name} loading="lazy" onError={() => setImages((current) => current.map((entry, i) => i === index ? { ...entry, url: "", failed: true } : entry))} />
          </button> : <div className="tool__viewed-image-failed" role="img" aria-label={t("tool.viewImageUnavailable", { name })}>
            <span aria-hidden="true">▧</span><span>{image.failed ? name : t("tool.viewImageLoading")}</span>
            {image.failed && <button type="button" onClick={() => retry(index)}>{t("tool.viewImageRetry")}</button>}
          </div>}
        </div>;
      })}
      {!showAll && images.length > 4 && <button className="tool__viewed-image-more" type="button" onClick={() => setShowAll(true)} aria-expanded="false">+{images.length - 4}</button>}
    </div>
    {activeImage?.url && <Suspense fallback={null}><ImageViewer open imageUrl={activeImage.url} imageName={activeImage.path.split(/[\\/]/).filter(Boolean).pop() || activeImage.path} onClose={() => setActive(null)} /></Suspense>}
  </>;
}

import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ChevronLeft, ChevronRight, Download, PenTool, X } from "lucide-react";
import { app } from "../lib/bridge";
import { useT } from "../lib/i18n";
import { useToast } from "../lib/toast";
import { ImageAnnotationEditor } from "./ImageAnnotationEditor";

/** One navigable entry of a multi-image viewer session (tl1289). */
export interface ImageViewerImage {
  url: string;
  name?: string;
}

/**
 * tl1411: image mime types the "save to local" button can persist in their
 * original format (the viewer only ever holds backend-issued data URLs, so
 * the bytes are the untouched source file). The extension is derived from the
 * data URL's mime, never re-encoded.
 */
const IMAGE_MIME_EXTENSIONS: Record<string, string> = {
  "image/png": ".png",
  "image/jpeg": ".jpg",
  "image/webp": ".webp",
  "image/gif": ".gif",
  "image/bmp": ".bmp",
};

function bytesToBase64(bytes: Uint8Array): string {
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(offset, Math.min(offset + 0x8000, bytes.length)));
  }
  return btoa(binary);
}

export interface ImageViewerProps {
  open: boolean;
  /** data-URL of the image to display */
  imageUrl: string;
  /** optional filename shown at the bottom */
  imageName?: string;
  onClose: () => void;
  /**
   * tl1289: ordered image list of the host message. When it holds more than
   * one entry, the viewer grows prev/next arrow buttons (hover-shown),
   * ←/→ key bindings and an index counter (e.g. 3/8). With zero or one
   * entry — or when the prop is omitted — the viewer behaves exactly as
   * before (no switch UI), so single-image callers are unaffected.
   */
  images?: ImageViewerImage[];
  /** which entry of `images` the viewer should start on (clamped) */
  initialIndex?: number;
}

/**
 * ImageViewer renders a full-size image preview in a portal overlay.
 *
 * It follows the same portal pattern as MermaidDiagram fullscreen:
 * the overlay is portaled into .chat-pane (fallback document.body) so it
 * covers the chat area without being clipped by overflow containers.
 *
 * tl1412: the toolbar grows an "annotate" button that swaps the preview for
 * the ImageAnnotationEditor (canvas overlay on top of the untouched image).
 * Finishing the edit hands the composite PNG to the composer attach channel
 * and closes the viewer; cancelling just returns to the plain preview.
 */
export function ImageViewer({ open, imageUrl, imageName, onClose, images, initialIndex }: ImageViewerProps) {
  const t = useT();
  const { showToast } = useToast();
  const [portalTarget, setPortalTarget] = useState<Element | null>(null);
  const [visible, setVisible] = useState(false);
  // tl1289: position inside the multi-image list; -1 means "single-image mode".
  const [index, setIndex] = useState(0);
  // tl1411: in-flight flag for the "save to local" flow so a double click can
  // never open two native save dialogs.
  const [saving, setSaving] = useState(false);
  // tl1412: annotation mode. Entering is explicit (toolbar button); leaving
  // is either cancel (back to the preview, original untouched) or complete
  // (composite PNG handed to the composer channel, viewer closes).
  const [annotating, setAnnotating] = useState(false);
  const [scale, setScale] = useState(1);
  const [zoomOrigin, setZoomOrigin] = useState("50% 50%");
  const [imageMenu, setImageMenu] = useState<{ x: number; y: number } | null>(null);
  const imageViewport = useRef<HTMLDivElement>(null);

  const total = images?.length ?? 0;
  const multi = total > 1;
  const safeIndex = multi ? Math.min(Math.max(index, 0), total - 1) : 0;
  const current = multi ? images![safeIndex] : { url: imageUrl, name: imageName };

  // Re-arm the starting position each time the viewer opens for another entry.
  useEffect(() => {
    if (!open || !multi) return;
    const wanted = initialIndex ?? 0;
    setIndex(Math.min(Math.max(wanted, 0), total - 1));
  }, [open, multi, initialIndex, total]);

  // Freshly opened viewers (and switched entries) always start in preview.
  useEffect(() => {
    if (!open) setAnnotating(false);
    if (!open) setScale(1);
  }, [open]);
  useEffect(() => {
    setAnnotating(false);
    setScale(1);
    setImageMenu(null);
  }, [imageUrl, safeIndex]);

  useEffect(() => {
    const viewport = imageViewport.current;
    if (!open || !viewport) return;
    const onWheel = (event: WheelEvent) => {
      event.preventDefault();
      const rect = viewport.getBoundingClientRect();
      setZoomOrigin(`${Math.max(0, Math.min(100, ((event.clientX - rect.left) / Math.max(1, rect.width)) * 100))}% ${Math.max(0, Math.min(100, ((event.clientY - rect.top) / Math.max(1, rect.height)) * 100))}%`);
      setScale((currentScale) => Math.max(0.5, Math.min(3, currentScale * Math.exp(-Math.max(-300, Math.min(300, event.deltaY)) * 0.002))));
    };
    viewport.addEventListener("wheel", onWheel, { passive: false });
    return () => viewport.removeEventListener("wheel", onWheel);
  }, [open, current.url]);

  const copyCurrentImage = useCallback(async () => {
    try {
      const source = await (await fetch(current.url)).blob();
      if (!source.type.startsWith("image/") || !navigator.clipboard?.write || typeof ClipboardItem === "undefined") throw new Error("Clipboard image support unavailable");
      const bitmap = await createImageBitmap(source);
      const canvas = document.createElement("canvas");
      canvas.width = bitmap.width;
      canvas.height = bitmap.height;
      canvas.getContext("2d")?.drawImage(bitmap, 0, 0);
      bitmap.close();
      const png = await new Promise<Blob>((resolve, reject) => canvas.toBlob((value) => value ? resolve(value) : reject(new Error("Could not encode PNG")), "image/png"));
      await navigator.clipboard.write([new ClipboardItem({ "image/png": png })]);
      showToast(t("imageViewer.copySucceeded"), "info");
    } catch (error) {
      showToast(t("imageViewer.copyFailed", { error: error instanceof Error ? error.message : String(error) }), "error");
    } finally { setImageMenu(null); }
  }, [current.url, showToast, t]);

  const goPrev = useCallback(() => {
    setIndex((i) => Math.max(0, Math.min(i, total - 1) - 1));
  }, [total]);
  const goNext = useCallback(() => {
    setIndex((i) => Math.min(total - 1, Math.max(i, 0) + 1));
  }, [total]);

  // tl1411: "save to local" — reuses the session-export two-step channel
  // (PickExportFile native save dialog + SaveExportFile base64 write), the
  // same path App.tsx uses for PNG session exports; the web build's mock
  // bridge implements both as a plain <a download>. The viewer only holds
  // backend-issued data URLs, so the payload bytes are the original file and
  // no re-encoding happens (PNG stays PNG, JPG stays JPG).
  const handleSaveToLocal = useCallback(async () => {
    if (saving) return;
    let mime = "";
    let payload = "";
    const dataUrl = /^data:([^;,]+);base64,([\s\S]+)$/.exec(current.url);
    if (dataUrl) {
      mime = dataUrl[1].toLowerCase();
      payload = dataUrl[2];
    } else {
      try {
        const mediaUrl = new URL(current.url, window.location.href);
        if (mediaUrl.origin !== window.location.origin || !mediaUrl.pathname.startsWith("/__reasonix_workspace_media/")) throw new Error("Unsupported image source");
        const response = await fetch(mediaUrl.href, { credentials: "same-origin" });
        if (!response.ok) throw new Error(`Image request failed (${response.status})`);
        mime = (response.headers.get("content-type") ?? "").split(";", 1)[0].trim().toLowerCase();
        if (!IMAGE_MIME_EXTENSIONS[mime]) throw new Error("Unsupported image type");
        payload = bytesToBase64(new Uint8Array(await response.arrayBuffer()));
      } catch (error) {
        showToast(t("imageViewer.saveFailed", { error: error instanceof Error ? error.message : String(error) }), "error");
        return;
      }
    }
    const ext = IMAGE_MIME_EXTENSIONS[mime] ?? "";
    if (!ext || !payload || typeof app.PickExportFile !== "function" || typeof app.SaveExportFile !== "function") {
      showToast(t("imageViewer.saveFailed", { error: "" }), "error");
      return;
    }
    const baseName = (current.name ?? "").trim() || "image";
    const dot = baseName.lastIndexOf(".");
    const stem = dot > 0 ? baseName.slice(0, dot) : baseName;
    setSaving(true);
    try {
      const path = await app.PickExportFile(`${stem}${ext}`, mime);
      if (!path) return; // user cancelled the save dialog
      await app.SaveExportFile(path, payload, true);
      showToast(t("externalOpener.saved", { path }), "info");
    } catch (err) {
      showToast(t("imageViewer.saveFailed", { error: err instanceof Error ? err.message : String(err) }), "error");
    } finally {
      setSaving(false);
    }
  }, [saving, current.url, current.name, showToast, t]);

  // Resolve portal target when opening.
  useEffect(() => {
    if (!open) {
      setVisible(false);
      setPortalTarget(null);
      return;
    }
    const target = document.querySelector(".chat-pane") ?? document.body;
    setPortalTarget(target);
    // Trigger enter animation on the next frame.
    const raf = requestAnimationFrame(() => setVisible(true));
    return () => cancelAnimationFrame(raf);
  }, [open]);

  // Close on Escape; tl1289: switch on ArrowLeft/ArrowRight in multi-image mode.
  // tl1412: while the annotation editor is up it owns Escape (capture-phase,
  // steps back editor → preview), so the viewer ignores all keys here.
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (annotating) return;
      if (event.key === "Escape") {
        onClose();
        return;
      }
      if (!multi) return;
      if (event.key === "ArrowLeft") goPrev();
      else if (event.key === "ArrowRight") goNext();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [open, onClose, multi, goPrev, goNext, annotating]);

  // Prevent body scroll while open.
  useEffect(() => {
    if (!open) return;
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      document.body.style.overflow = prev;
    };
  }, [open]);

  const handleBackdropClick = useCallback(
    (e: React.MouseEvent) => {
      // tl1412: a stray click on the dark border must never throw away an
      // in-progress annotation session; only plain preview closes this way.
      if (annotating) return;
      // tl1411: everything on the mask counts as blank except the visible
      // content itself (the image and its filename caption). The invisible
      // `.image-viewer__content` wrapper is the flex box that centers them —
      // its inter-image gap and margin strips read as blank to users, so a
      // direct hit on the wrapper closes too. Clicks that start on the image
      // or the caption bubble up with their own targets and never close.
      if (e.target === e.currentTarget) {
        onClose();
        return;
      }
      const target = e.target;
      if (target instanceof Element && target.classList.contains("image-viewer__content")) onClose();
    },
    [onClose, annotating],
  );

  const handleAnnotateComplete = useCallback(() => {
    // The editor already handed the composite PNG to the composer attach
    // channel (window event); close the whole viewer like a completed action.
    setAnnotating(false);
    onClose();
  }, [onClose]);

  if (!open || !portalTarget || !current.url) return null;

  const overlay = (
    <div
      className={`image-viewer-backdrop${visible ? " image-viewer--enter" : ""}`}
      onClick={handleBackdropClick}
      role="dialog"
      aria-modal="true"
      aria-label={current.name || t("imageViewer.title")}
    >
      <button
        className="image-viewer__save"
        type="button"
        onClick={handleSaveToLocal}
        disabled={saving}
        aria-label={t("imageViewer.saveToLocal")}
        title={t("imageViewer.saveToLocal")}
      >
        <Download size={20} />
      </button>
      {!annotating && (
        <>
          <button
            className="image-viewer__close"
            type="button"
            onClick={onClose}
            aria-label={t("imageViewer.closePreview")}
          >
            <X size={22} />
          </button>
          <button
            className="image-viewer__annotate"
            type="button"
            onClick={() => setAnnotating(true)}
            aria-label={t("imageViewer.annotate")}
            title={t("imageViewer.annotate")}
          >
            <PenTool size={18} />
          </button>
          {multi && (
            <>
              <div className="image-viewer__counter">
                {safeIndex + 1} / {total}
              </div>
              <button
                className="image-viewer__nav image-viewer__nav--prev"
                type="button"
                onClick={goPrev}
                disabled={safeIndex <= 0}
                aria-label={t("imageViewer.prevImage")}
              >
                <ChevronLeft size={22} />
              </button>
              <button
                className="image-viewer__nav image-viewer__nav--next"
                type="button"
                onClick={goNext}
                disabled={safeIndex >= total - 1}
                aria-label={t("imageViewer.nextImage")}
              >
                <ChevronRight size={22} />
              </button>
            </>
          )}
        </>
      )}
      {annotating ? (
        <ImageAnnotationEditor
          imageUrl={current.url}
          imageName={current.name}
          onCancel={() => setAnnotating(false)}
          onComplete={handleAnnotateComplete}
        />
      ) : (
        <div className="image-viewer__content" ref={imageViewport} onDoubleClick={() => { setScale(1); setZoomOrigin("50% 50%"); }} onContextMenu={(event) => { event.preventDefault(); setImageMenu({ x: Math.max(8, Math.min(event.clientX, window.innerWidth - 184)), y: Math.max(8, Math.min(event.clientY, window.innerHeight - 96)) }); }}>
          <img
            className="image-viewer__image"
            src={current.url}
            alt={current.name || ""}
            draggable={false}
            style={{ transform: `scale(${scale})`, transformOrigin: zoomOrigin }}
          />
          {current.name && <div className="image-viewer__name">{current.name}</div>}
        </div>
      )}
      {!annotating && <div className="image-viewer__zoom" aria-label={t("imageViewer.zoom")}>
        <button type="button" onClick={() => setScale((value) => Math.max(0.5, value - 0.1))} aria-label={t("imageViewer.zoomOut")}>−</button>
        <span>{Math.round(scale * 100)}%</span>
        <button type="button" onClick={() => setScale((value) => Math.min(3, value + 0.1))} aria-label={t("imageViewer.zoomIn")}>+</button>
      </div>}
      {imageMenu && <div className="image-viewer__context-menu" style={{ left: imageMenu.x, top: imageMenu.y }} role="menu">
        <button type="button" role="menuitem" onClick={() => void copyCurrentImage()}>{t("imageViewer.copyImage")}</button>
        <button type="button" role="menuitem" onClick={() => { setImageMenu(null); void handleSaveToLocal(); }}>{t("imageViewer.saveToLocal")}</button>
      </div>}
    </div>
  );

  return createPortal(overlay, portalTarget);
}

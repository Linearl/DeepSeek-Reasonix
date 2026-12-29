import { act } from "react";

// MessageAttachments resolves sibling previews and then mounts a lazy viewer
// in a portal. Click the real card first so the first open still exercises
// that cold path. Loading the module alone isn't proof that a dialog opened.
export async function openViewer(thumb: HTMLElement): Promise<void> {
  const expected = thumb.querySelector(".msg-attachment__name")?.textContent;
  if (!expected || document.querySelector(".image-viewer-backdrop")) {
    throw new Error("expected a named attachment and a closed viewer before clicking");
  }
  await act(async () => { thumb.click(); });
  await act(async () => { await import("../components/ImageViewer"); });
  const deadline = performance.now() + 2000;
  while (!document.querySelector(".image-viewer-backdrop .image-viewer__image")) {
    if (performance.now() >= deadline) throw new Error("viewer did not mount after clicking " + expected);
    await act(async () => { await new Promise<void>((resolve) => setTimeout(resolve, 0)); });
  }
  const dialogs = document.querySelectorAll(".image-viewer-backdrop");
  const image = dialogs[0]?.querySelector<HTMLImageElement>(".image-viewer__image");
  if (dialogs.length !== 1 || !image || image.alt !== expected || !image.getAttribute("src")) {
    throw new Error("expected exactly one viewer showing " + expected);
  }
}

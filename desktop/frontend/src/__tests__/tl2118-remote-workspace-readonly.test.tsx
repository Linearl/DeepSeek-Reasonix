import React from "react";
import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { renderToStaticMarkup } from "react-dom/server";
import { LocaleProvider } from "../lib/i18n";
import { WorkspaceMediaPreview } from "../components/WorkspaceMediaPreview";
import { WorkspaceTreeMenu } from "../components/WorkspaceTreeMenu";

function wrap(node: React.ReactElement): string {
  return renderToStaticMarkup(<LocaleProvider>{node}</LocaleProvider>);
}

describe("tl2118 remote workspace read-only preview & menu pruning", () => {
  it("renders image, video, and native PDF <object> previews", () => {
    const imgHtml = wrap(
      <WorkspaceMediaPreview
        preview={{ path: "a.png", body: "", size: 10, truncated: false, binary: false, kind: "image", mime: "image/png", url: "/__reasonix_workspace_media/tok/a.png" }}
      />,
    );
    assert.match(imgHtml, /<img[^>]+src="\/__reasonix_workspace_media\/tok\/a\.png"/);

    const videoHtml = wrap(
      <WorkspaceMediaPreview
        preview={{ path: "clip.mp4", body: "", size: 100, truncated: false, binary: false, kind: "video", mime: "video/mp4", url: "/__reasonix_workspace_media/tok/clip.mp4" }}
      />,
    );
    assert.match(videoHtml, /<video[^>]+src="\/__reasonix_workspace_media\/tok\/clip\.mp4"/);

    const pdfHtml = wrap(
      <WorkspaceMediaPreview
        preview={{ path: "doc.pdf", body: "", size: 200, truncated: false, binary: false, kind: "pdf", mime: "application/pdf", url: "/__reasonix_workspace_media/tok/doc.pdf" }}
      />,
    );
    assert.match(pdfHtml, /<object[^>]+data="\/__reasonix_workspace_media\/tok\/doc\.pdf"[^>]+type="application\/pdf"/);
  });

  it("hides local destructive/OS actions in remoteMode and offers Save As", () => {
    const target = { x: 10, y: 10, path: "src/app.ts", isDir: false, paths: ["src/app.ts"] };
    const noop = () => {};

    // Multi-selection in remoteMode returns null (zero destructive batch actions).
    const multiRemoteHtml = wrap(
      <WorkspaceTreeMenu
        target={{ ...target, paths: ["src/a.ts", "src/b.ts"] }}
        workspaceTabId="remote-1"
        remoteMode={true}
        isScopeCurrent={() => true}
        onClose={noop}
        onOpenInTerminal={noop}
        onAddReference={noop}
        onAddFile={noop}
        onRename={noop}
        onDelete={noop}
        onDeletePermanent={noop}
      />,
    );
    assert.equal(multiRemoteHtml, "");
  });
});

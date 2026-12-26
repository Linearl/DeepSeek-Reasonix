import { useEffect, useState } from "react";
import { Download } from "lucide-react";
import { app } from "../lib/bridge";
import { useT } from "../lib/i18n";

// tl2528: generate_speech renders its saved attachment inline on the tool
// card through the same workspace media channel the explorer uses —
// ReadFileForTab mints a short-lived media token for the file, and the URL is
// same-origin and Range-capable, so one native <audio controls> is the whole
// player. The download anchor rides the same route's ?download=1 attachment
// semantics. No second render system: the failed state falls back to the
// path-as-text the tool result already carries.
export function ViewedAudio({ path, tabId }: { path: string; tabId?: string }) {
  const t = useT();
  const [url, setUrl] = useState("");
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    setUrl("");
    setFailed(false);
    if (!tabId) {
      setFailed(true);
      return;
    }
    void app.ReadFileForTab(tabId, path).then((preview) => {
      if (!live) return;
      if (preview.kind === "audio" && preview.url && !preview.err) setUrl(preview.url);
      else setFailed(true);
    }).catch(() => {
      if (live) setFailed(true);
    });
    return () => { live = false; };
  }, [path, tabId]);
  const name = path.split(/[\\/]/).filter(Boolean).pop() || path;
  if (!url) {
    return <div className="tool__viewed-audio-failed" role="status" aria-label={name}>
      <span aria-hidden="true">♪</span><span>{failed ? name : t("tool.viewImageLoading")}</span>
    </div>;
  }
  return <div className="tool__viewed-audio">
    <audio controls preload="metadata" src={url} aria-label={name} />
    <a
      className="tool__viewed-audio-download"
      href={`${url}${url.includes("?") ? "&" : "?"}download=1`}
      download={name}
      aria-label={t("tool.downloadAudio")}
      title={t("tool.downloadAudio")}
      data-transcript-selection-ignore
    >
      <Download size={14} aria-hidden="true" />
    </a>
  </div>;
}

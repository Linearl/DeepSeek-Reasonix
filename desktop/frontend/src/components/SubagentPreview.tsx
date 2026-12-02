import "./SubagentDetails.css";

import { Markdown } from "./Markdown";
import { ReasoningSummary } from "./ReasoningSummary";
import { useT } from "../lib/i18n";
import { useReasoningScrollFollow } from "../lib/useReasoningScrollFollow";
import type { LiveStream, SubagentProgress } from "../lib/useController";

type SubagentPreviewProps = {
  progress: SubagentProgress;
  running?: boolean;
  liveStream?: LiveStream;
  showReasoning: boolean;
  reasoningOpen: boolean;
  onReasoningToggle: () => void;
  onReasoningOpen: () => void;
};

export function SubagentPreview({
  progress,
  running = false,
  liveStream,
  showReasoning,
  reasoningOpen,
  onReasoningToggle,
  onReasoningOpen,
}: SubagentPreviewProps) {
  const t = useT();
  const reasoningText = progress.reasoning || liveStream?.reasoning || "";
  const answerText = progress.text || liveStream?.text || "";
  const [textPreRef, handleTextScroll] = useReasoningScrollFollow<HTMLPreElement>(answerText, running && Boolean(answerText));
  return (
    <div className="tool__subagent-preview">
      {reasoningText && showReasoning && (
        <div className="tool__subagent-preview-section">
          <button
            type="button"
            className="tool__subagent-preview-label tool__subagent-preview-label--toggle"
            onClick={onReasoningToggle}
            aria-expanded={reasoningOpen}
          >
            {t("subagent.preview.reasoning")}
          </button>
          {reasoningOpen ? (
            <div className="tool__subagent-preview-text tool__subagent-preview-text--markdown">
              <Markdown text={reasoningText} streaming={progress.phase === "reasoning" || (running && Boolean(liveStream?.reasoning) && !liveStream?.reasoningComplete)} />
            </div>
          ) : (
            <ReasoningSummary
              text={reasoningText}
              streaming={progress.phase === "reasoning" || (running && Boolean(liveStream?.reasoning) && !liveStream?.reasoningComplete)}
              onOpen={onReasoningOpen}
            />
          )}
        </div>
      )}
      {answerText && (
        <div
          className="tool__subagent-preview-section"
          data-subagent-live-text="true"
          data-streaming={running && Boolean(liveStream?.text) ? "true" : undefined}
        >
          <div className="tool__subagent-preview-label">{t("subagent.preview.text")}</div>
          <pre ref={textPreRef} className="tool__subagent-preview-text" onScroll={handleTextScroll}>{answerText}</pre>
        </div>
      )}
      {progress.notice && (
        <div className="tool__subagent-preview-section">
          <div className="tool__subagent-preview-label">{t("subagent.preview.notice")}</div>
          <pre className="tool__subagent-preview-text">{progress.notice}</pre>
        </div>
      )}
      {progress.truncated && <div className="tool__note">{t("subagent.preview.truncated")}</div>}
    </div>
  );
}

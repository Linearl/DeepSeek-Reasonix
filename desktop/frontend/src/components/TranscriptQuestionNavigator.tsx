import { forwardRef, useCallback, useImperativeHandle, useState } from "react";
import { useT } from "../lib/i18n";
import { useTranscriptHistoryNavigation } from "../lib/useTranscriptHistoryNavigation";
import type { QuestionAnchor } from "../lib/transcriptGrouping";
import type { QuestionTurnPreview } from "../lib/transcriptStore";
import { QuestionJumpBar } from "./QuestionJumpBar";

export type TranscriptQuestionNavigatorHandle = { retry: () => void };
export default forwardRef<TranscriptQuestionNavigatorHandle,
  Parameters<typeof useTranscriptHistoryNavigation>[0] & {
    questions: QuestionAnchor[]; totalQuestions: number; activeTurn: number | null;
    /** tl1698：跳到转录底部（末刻度）。窗口停在中段页时由 Transcript 包装成
     *  「载入末页 + 回底」（question-jump-latest），否则是内核 scrollToBottom。 */
    onJumpBottom?: () => void;
    /** tl2657: 会话仍有未载入的更近内容（目录范围标签用）。 */
    hasOlderHistory?: boolean;
    /** tl2657: 窗口外问的按需摘录读取（store 单例直达，只读不驻留）。 */
    onPreviewTurn?: (turn: number) => Promise<QuestionTurnPreview | undefined>;
  }
>(function TranscriptQuestionNavigator({ questions, totalQuestions, activeTurn, onJumpBottom,
  hasOlderHistory, onPreviewTurn, ...ownership }, ref) {
  const t = useT();
  const { pendingQuestion, navigate, retry } = useTranscriptHistoryNavigation(ownership);
  useImperativeHandle(ref, () => ({ retry }), [retry]);
  // tl2657: on-demand excerpts for questions outside the resident window.
  // Bounded by the store's LRU; this map only mirrors fetched entries. The
  // navigator mounts per session key (Transcript keys it), so a session
  // switch starts from an empty cache — no cross-session leakage.
  const [remotePreviews, setRemotePreviews] = useState<Map<number, QuestionTurnPreview>>(new Map());
  const handlePreviewTurn = useCallback((turn: number) => {
    if (!onPreviewTurn) return;
    void onPreviewTurn(turn).then((preview) => {
      if (!preview) return;
      setRemotePreviews((previous) => {
        const next = new Map(previous);
        next.set(turn, preview);
        return next;
      });
    });
  }, [onPreviewTurn]);
  return <>
    {/* tl1698：末刻度 = 转录底部。onJumpBottom 由 Transcript 传入（内核的
        scrollToBottom 是 hook 级函数，不在 kernel 类上）；tl2657 起窗口停在中
        段页时它被包装为「载入末页 + 回底」。 */}
    <QuestionJumpBar loadedQuestions={questions} totalQuestions={totalQuestions} activeTurn={activeTurn} onJump={navigate}
      onJumpBottom={onJumpBottom} hasOlderHistory={hasOlderHistory} remotePreviews={remotePreviews}
      onPreviewTurn={handlePreviewTurn} />
    {pendingQuestion && <div className="transcript-navigation-overlay" data-question-jump-mask="true" data-question-jump-phase="loading" role="status" aria-live="polite"><span className="transcript-navigation-overlay__spinner" aria-hidden="true" /><span>{t("common.loading")}</span></div>}
  </>;
});

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { Item } from "./useController";
import {
  activeQuestionTurn,
  assistantResponsesByUser,
  attachmentOnlyQuestionText,
  compactQuestionText,
  lastQuestionTurn,
  questionAnchorId,
  questionTurnsById,
  type QuestionAnchor,
  type QuestionAnchorPosition,
  type QuestionPreviewStatus,
} from "./transcriptGrouping";

export function useTranscriptQuestions(
  items: Item[],
  historyStartTurn: number,
  historyTotalTurns: number,
  scrollElement: HTMLElement | null,
  scheduleTailSync: () => void,
  // tl1571: checkpoint 列表非空时，可见序号回退不得充当 rewind 目标编号
  // （display 序号与 checkpoint turn 编号域重叠会错配旧边界）。见
  // questionTurnsById。
  hasCheckpoints = false,
) {
  const [questions, loadedByTurn, totalQuestions] = useMemo(() => {
    const loaded = new Map<number, QuestionAnchor>();
    // tl2251: each anchor carries its turn's first assistant reply so the jump
    // bar's hover preview shows both sides (empty for streaming/tool-only turns).
    const responses = assistantResponsesByUser(items);
    // tl2657: turns with a still-streaming assistant reply preview as
    // "generating" — never confuse them with settled unanswered turns.
    const streamingByUser = new Set<string>();
    let pendingUserId: string | null = null;
    for (const item of items) {
      if (item.kind === "user") {
        pendingUserId = item.id;
      } else if (pendingUserId !== null && item.kind === "assistant") {
        if (item.streaming) streamingByUser.add(pendingUserId);
        else if (item.text.trim() !== "") pendingUserId = null;
      }
    }
    let nextTurn = historyStartTurn > 0 ? historyStartTurn - 1 : 0;
    for (const item of items) {
      if (item.kind !== "user") continue;
      const turn = item.historyTurn != null && item.historyTurn > 0 ? item.historyTurn - 1 : nextTurn;
      const text = compactQuestionText(item.text);
      const response = responses.get(item.id) || undefined;
      // tl2657: answered → generating → attachment-only → unanswered.
      const status: QuestionPreviewStatus = response
        ? "answered"
        : streamingByUser.has(item.id)
          ? "streaming"
          : attachmentOnlyQuestionText(text)
            ? "attachments-only"
            : "unanswered";
      loaded.set(turn, {
        id: item.id,
        text,
        turn,
        checkpointTurn: item.checkpointTurn,
        response,
        status,
      });
      nextTurn = Math.max(nextTurn, turn + 1);
    }
    return [Array.from(loaded.values()).sort((a, b) => a.turn - b.turn), loaded, Math.max(historyTotalTurns, nextTurn)] as const;
  }, [historyStartTurn, historyTotalTurns, items]);
  const [activeQuestion, setActiveQuestion] = useState<number | null>(null);
  const frameRef = useRef<number | null>(null);
  const turnsByAnchor = useMemo(() => new Map(questions.map((question) => [questionAnchorId(question.id), question.turn])), [questions]);

  const sync = useCallback(() => {
    if (!scrollElement || questions.length === 0) return;
    const top = scrollElement.getBoundingClientRect().top;
    const positions: QuestionAnchorPosition[] = [];
    scrollElement.querySelectorAll<HTMLElement>("[data-question-anchor]").forEach((anchor) => {
      const turn = turnsByAnchor.get(anchor.id);
      if (turn != null) positions.push({ turn, top: anchor.getBoundingClientRect().top - top });
    });
    const active = activeQuestionTurn(positions);
    if (active != null) setActiveQuestion(active);
  }, [questions.length, scrollElement, turnsByAnchor]);
  const scheduleSync = useCallback(() => {
    if (frameRef.current != null) return;
    frameRef.current = requestAnimationFrame(() => { frameRef.current = null; sync(); });
  }, [sync]);
  useEffect(() => () => { if (frameRef.current != null) cancelAnimationFrame(frameRef.current); }, []);
  // tl2568：定位初始化只跟「末问是谁」走。流式输出每来一片都会重建 items 与问题列表
  // （tl2251 的回复预览要跟着内容更新），但问题集合并没有变；此前列表一换引用就先把定位
  // 重置为末问、下一动画帧再按视口算回，读者停在中段时高亮、抽样刻度与无障碍读数就会
  // 「末问 → 当前问」来回跳。切会话、新提问、回退都会换掉末问，仍走这里的重置；
  // 其余更新只同步位置，定位不变就不产生重渲染。
  const lastQuestion = questions[questions.length - 1];
  const lastQuestionKey = lastQuestion ? `${lastQuestion.turn}:${lastQuestion.id}` : "";
  const lastQuestionKeyRef = useRef<string | null>(null);
  useEffect(() => {
    if (lastQuestionKey !== lastQuestionKeyRef.current) {
      lastQuestionKeyRef.current = lastQuestionKey;
      setActiveQuestion(lastQuestion?.turn ?? null);
    }
    scheduleSync();
  }, [lastQuestion, lastQuestionKey, scheduleSync]);

  const tailRef = useRef({ total: 0, lastId: "" });
  useEffect(() => {
    const lastId = questions[questions.length - 1]?.id ?? "";
    const previous = tailRef.current;
    tailRef.current = { total: totalQuestions, lastId };
    if (previous.total > 0 && totalQuestions > previous.total && lastId !== previous.lastId) {
      // Following a new question is automatic, so it goes through the guarded path:
      // scheduleTailSync returns immediately unless the kernel still owns the tail.
      // scrollToBottom would end the reader's gesture and pull the viewport back — which is
      // what a growing question count used to do while the user was reading (task 100).
      scheduleTailSync();
    }
  }, [questions, scheduleTailSync, totalQuestions]);

  const userTurns = useMemo(() => questionTurnsById(questions, hasCheckpoints), [questions, hasCheckpoints]);
  const turnForUser = useCallback((item: Extract<Item, { kind: "user" }>) => userTurns.get(item.id), [userTurns]);
  return [
    questions, loadedByTurn, totalQuestions, activeQuestion, setActiveQuestion,
    scheduleSync, turnForUser, lastQuestionTurn(questions, userTurns),
  ] as const;
}

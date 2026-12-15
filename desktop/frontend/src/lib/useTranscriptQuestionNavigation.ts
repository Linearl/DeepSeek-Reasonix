import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { Item } from "./useController";
import {
  activeQuestionTurn,
  assistantResponsesByUser,
  compactQuestionText,
  lastQuestionTurn,
  questionAnchorId,
  questionTurnsById,
  type QuestionAnchor,
  type QuestionAnchorPosition,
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
    let nextTurn = historyStartTurn > 0 ? historyStartTurn - 1 : 0;
    for (const item of items) {
      if (item.kind !== "user") continue;
      const turn = item.historyTurn != null && item.historyTurn > 0 ? item.historyTurn - 1 : nextTurn;
      loaded.set(turn, {
        id: item.id,
        text: compactQuestionText(item.text),
        turn,
        checkpointTurn: item.checkpointTurn,
        response: responses.get(item.id) || undefined,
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
  useEffect(() => {
    setActiveQuestion(questions[questions.length - 1]?.turn ?? null);
    scheduleSync();
  }, [questions, scheduleSync]);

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

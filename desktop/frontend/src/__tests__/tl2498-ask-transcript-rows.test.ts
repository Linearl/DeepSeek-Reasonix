import { historyMessagesToItems } from "../lib/useController";
import { historyNoticeItems } from "../lib/controllerNotices";
import type { HistoryMessage, WireAskRecord } from "../lib/types";

function equal(actual: unknown, expected: unknown, message: string) {
  if (actual !== expected) throw new Error(`${message}: got ${String(actual)}, want ${String(expected)}`);
}

// tl2498 重建链半边：ask 提问/回答行（askRecord）经两条水合转换
// （historyMessagesToItems 单发通道 / historyNoticeItems 分页 store 通道）
// 各自成行，带 askId 关联——断线重连/历史加载后 ask 卡片可从 transcript
// 重建。破坏即红：摘任一转换分支即红。

const question: WireAskRecord = {
  askId: "ask-1",
  kind: "question",
  questions: [{ id: "q1", header: "Scope", prompt: "Which color?", options: [{ label: "Blue" }, { label: "Green" }] }],
};
const answer: WireAskRecord = {
  askId: "ask-1",
  kind: "answer",
  questions: question.questions,
  answers: [{ questionId: "q1", selected: ["Green"] }],
  outcome: "answered",
};

const rows: HistoryMessage[] = [
  { role: "notice", code: "ask_question", content: "1. Which color?", askRecord: question, createdAt: 1 },
  { role: "notice", code: "ask_answer", content: "The user answered: - Scope: Green", askRecord: answer, createdAt: 2 },
];

const { items } = historyMessagesToItems(rows, "h1-", 0);
equal(items.length, 2, "the ask question and answer each rebuild their own row");
const qItem = items[0];
const aItem = items[1];
if (qItem.kind !== "notice" || qItem.askRecord?.kind !== "question" || qItem.askRecord.askId !== "ask-1") {
  throw new Error(`question row lost its record: ${JSON.stringify(qItem)}`);
}
if (qItem.text !== "1. Which color?") {
  throw new Error(`question row lost the searchable text: ${qItem.text}`);
}
if (aItem.kind !== "notice" || aItem.askRecord?.kind !== "answer" || aItem.askRecord.askId !== "ask-1") {
  throw new Error(`answer row lost its record: ${JSON.stringify(aItem)}`);
}
equal(aItem.askRecord?.answers?.[0]?.selected?.[0], "Green", "the answer row keeps the final pick for the card rebuild");
equal(aItem.askRecord?.outcome, "answered", "the answer row keeps the outcome");

// 分页 store 通道同一语义（transcriptStore 的 convertRecord 走 historyNoticeItems）。
for (const [index, row] of rows.entries()) {
  const storeItems = historyNoticeItems(row, `he:row${index}`);
  equal(storeItems.length, 1, "the store channel renders one row per ask record");
  const item = storeItems[0];
  if (item.kind !== "notice" || item.askRecord?.askId !== "ask-1") {
    throw new Error(`store channel row lost the ask record: ${JSON.stringify(item)}`);
  }
  equal(item.askRecord?.kind, row.askRecord?.kind, "store channel keeps the row face");
}

console.log("tl2498 ask transcript row tests passed");

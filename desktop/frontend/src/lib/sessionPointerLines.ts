// tl2173 引入、tl2409 批 A 下沉：@ sessions: 指针行的发送侧序列化。
// 从 Composer.tsx 拆到 lib 层，让 tl2409 的统一格式化入口
// （lib/referenceEntries.ts）可以逐字同源地复用（A8），避免前端组件与
// lib 的循环依赖。行为逐字节不变。
//
// 红线（tl2173）：指针路径不读会话内容——本层 pure & synchronous，零桥
// 调用；red-line 测试断言 app.PreviewSession 在指针路径零调用。

import type { Translator } from "./i18n";
import { shortContactId } from "./collabContactNames";
import type { SessionPointer } from "./sessionCatalogTypes";

// One pointer line. A pointer without contact_id is an invalid reference
// (red-line ②): it cannot be resolved by session_hub, so it renders nothing.
export function formatSessionPointerEntryLine(pointer: SessionPointer, t: Translator): string | null {
  const contactId = (pointer.contactId ?? "").trim();
  if (!contactId) return null;
  const topicId = (pointer.topicId ?? "").trim();
  const title = pointer.title || shortContactId(contactId);
  return topicId
    ? t("composer.sessionPointerEntry", { title, contactId, topicId })
    : t("composer.sessionPointerEntryNoTopic", { title, contactId });
}

// All pointers joined one per line; empty when none of them is valid.
export function formatSessionPointersContext(pointers: SessionPointer[], t: Translator): string {
  const lines: string[] = [];
  for (const pointer of pointers) {
    const line = formatSessionPointerEntryLine(pointer, t);
    if (line) lines.push(line);
  }
  return lines.join("\n");
}

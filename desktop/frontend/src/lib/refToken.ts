// refToken mirrors the Go @-token grammar in internal/control/refs.go: a token
// is a run of non-whitespace, except that a backslash-escaped space or tab
// stays inside the token. Any other backslash is literal so Windows separators
// keep their meaning. escapeRefPath/unescapeRefPath are the inverse pair the
// control layer applies when resolving refs on submit.

// One token character: an escaped space/tab pair, or any non-whitespace byte.
const TOKEN_CHAR = String.raw`(?:\\[ \t]|[^\s])`;

// The @token ending at the cursor (token may be empty while still typing).
export const activeRefTokenRe = new RegExp(`(?:^|\\s)@(${TOKEN_CHAR}*)$`);

// All @tokens in a text, for display badge extraction.
export function refTokenRe(): RegExp {
  return new RegExp(`(^|\\s)@(${TOKEN_CHAR}+)`, "g");
}

// tl2409 批 A（R6b/c）：@ / # 触发放宽——token 不再要求位于全文末尾，
// 只要求位于光标处（光标前是行首或空白；token 后接空白或换行时同样处于
// 触发态，即用户在 token 后补了空格菜单仍开着）。返回 token 的起止位置，
// 识别与替换共用同一段范围——替换只动 [start, end)，前后文本逐字不变，
// 禁止任何长度倒推。
//
// 同段同源实现：把光标前的文本截出来，紧邻光标前的空白属于「token 之后
// 的分隔」而非 token 本体，剥掉后按既有末尾锚定正则匹配一次。

export interface ActiveRefTokenRange {
  /** '@' 字符的位置（token 起点）。 */
  start: number;
  /** token 结束位置（不含 token 之后的空白）。 */
  end: number;
  /** '@' 之后到 end 的原始 token 文本（可含转义空格对）。 */
  raw: string;
}

export function activeRefTokenAt(text: string, caret: number): ActiveRefTokenRange | null {
  const cursor = Math.max(0, Math.min(caret, text.length));
  const head = text.slice(0, cursor);
  // 「后接空白或换行也可触发」：剥掉紧邻光标前的空白再匹配——token 后
  // 的分隔空格不参与 token 本体。
  const trimmed = head.replace(/\s+$/u, "");
  const match = activeRefTokenRe.exec(trimmed);
  if (!match) return null;
  const rawStart = match.index + match[0].length - match[1].length - 1;
  return { start: rawStart, end: trimmed.length, raw: match[1] };
}

// # 触发（past:chats）的同构放宽。返回值含 from/to 双端，替换与既有
// PastChatToken 消费方共用。
export interface ActivePastChatTokenRange {
  /** '#' 字符的位置。 */
  from: number;
  /** token 结束位置（不含之后的空白）。 */
  to: number;
  query: string;
}

export function activePastChatTokenAt(text: string, caret: number): ActivePastChatTokenRange | null {
  const cursor = Math.max(0, Math.min(caret, text.length));
  const head = text.slice(0, cursor);
  const trimmed = head.replace(/\s+$/u, "");
  const match = /(?:^|\s)#([^\s#]*)$/u.exec(trimmed);
  if (!match) return null;
  const hashStart = match.index + match[0].length - match[1].length - 1;
  return { from: hashStart, to: trimmed.length, query: match[1] };
}

export function escapeRefPath(path: string): string {
  return path.replace(/[ \t]/g, (ws) => "\\" + ws);
}

export function unescapeRefPath(token: string): string {
  return token.replace(/\\([ \t])/g, "$1");
}

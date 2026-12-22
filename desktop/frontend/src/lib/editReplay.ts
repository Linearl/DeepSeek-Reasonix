import { restoreAttachmentRefsForSubmit } from "./attachmentDisplay";
import { invocationSegmentsFromMessage, serializeInvocationSubmit, type ComposerInvocation } from "./invocationDisplay";
import { SELECTED_TEXT_CONTEXT_OPEN, splitSelectedTextContext } from "./selectedTextContext";
import { hasTranscriptHeader, parseSubmitHeadRefBlock, splitTranscriptFromRemainder } from "./submitHeadRefBlock";

export function replaySubmitText(
  originalSubmitText: string | undefined,
  originalDisplayText: string,
  nextDisplayText: string,
  fallbackSubmitText: string,
): string {
  const originalSubmit = (originalSubmitText ?? "").trim();
  const originalDisplay = originalDisplayText.trim();
  const nextDisplay = nextDisplayText.trim();
  const fallbackSubmit = fallbackSubmitText.trim();
  if (!originalSubmit || originalSubmit === originalDisplay) return fallbackSubmit;
  if (nextDisplay === originalDisplay) return originalSubmit;

  const invocationSegments = invocationSegmentsFromMessage(originalDisplay, originalSubmit);
  const invocationItems = invocationSegments.filter((segment) => segment.type === "invocation");
  if (invocationItems.length > 0) {
    const scale = originalDisplay.length > 0 ? nextDisplay.length / originalDisplay.length : 0;
    const invocations: ComposerInvocation[] = invocationItems.map((segment, index) => ({
      id: `edit-invocation-${index}`,
      offset: index === 0 ? 0 : Math.min(nextDisplay.length, Math.round(segment.offset * scale)),
      command: {
        name: segment.invocation.name,
        description: "",
        kind: segment.invocation.kind ?? "skill",
      },
    }));
    const serialized = serializeInvocationSubmit(fallbackSubmit, invocations).trim();
    // Keep any hidden submit prefix (referenced-session context, memory
    // framing) exactly like the plain-text branch below: the display maps to
    // the serialized slash tail of the original submit, and everything before
    // that tail rides along unchanged. No match (e.g. attachment-expanded
    // tails) falls back to the bare serialized form.
    const originalInvocations: ComposerInvocation[] = invocationItems.map((segment, index) => ({
      id: `edit-invocation-original-${index}`,
      offset: segment.offset,
      command: {
        name: segment.invocation.name,
        description: "",
        kind: segment.invocation.kind ?? "skill",
      },
    }));
    const originalSerialized = serializeInvocationSubmit(originalDisplay, originalInvocations).trim();
    if (originalSerialized && originalSubmit.length > originalSerialized.length && originalSubmit.endsWith(originalSerialized)) {
      return `${originalSubmit.slice(0, originalSubmit.length - originalSerialized.length)}${serialized}`.trim();
    }
    return serialized;
  }

  const originalFallbackSubmit = restoreAttachmentRefsForSubmit(originalDisplay).trim();
  if (originalFallbackSubmit && originalSubmit.endsWith(originalFallbackSubmit)) {
    return `${originalSubmit.slice(0, originalSubmit.length - originalFallbackSubmit.length)}${fallbackSubmit}`.trim();
  }
  return fallbackSubmit;
}

export function replaySubmitTextPreservingSelectedContext(
  originalSubmitText: string | undefined,
  originalDisplayText: string,
  nextDisplayText: string,
  fallbackSubmitText: string,
): string {
  return replaySubmitTextEx(originalSubmitText, originalDisplayText, nextDisplayText, fallbackSubmitText).submit;
}

// ── tl2413（批 B）R3/A26：编辑重发引用保真 ──────────────────────────────────
//
// replaySubmitText 的裸 string 返回值无法区分「保真成功」与「退化成裸底稿」：
// 尾部匹配失败（路径别名 / 粘贴块展开等正文提交形态不可由显示稿还原）时它
// 静默返回 fallbackSubmit，隐藏前缀（编号引用段 / 指针块 / 转录块）就此丢失
// ——§2.4 五格表的格 3 / 格 4（已复现）。replaySubmitTextEx 把这个分叉显式
// 化，三层保真：
//   exact    — 现有路径即保真（不改直通 / 尾部可逆匹配 / 原本无隐藏头）。
//   restored — 尾部匹配失败，但提交稿头部是可证的引用段（parseSubmitHeadRef
//              Block 严格模板 + 显示稿互证），剥头后把正文区间替换为编辑稿、
//              头部逐字拼回；转录块只信 footer 唯一切分（R2 红线：伪分隔不
//              猜边界）。
//   degraded — 不可证（头部不合法 / 互证冲突 / 转录伪分隔 / 截断）。submit
//              为空串，调用方必须停下让用户显式选择（A26：回退与提交调用均
//              为 0、编辑稿仍在）；visibleOnly = 编辑区可见正文的提交形态
//              （不带任何隐藏上下文），供「以新消息仅发送可见正文」使用。

export type ReplayFidelity = "exact" | "restored" | "degraded";

export interface ReplaySubmitOutcome {
  /** 保真提交稿；degraded 时为空串（调用方不得用它提交）。 */
  submit: string;
  fidelity: ReplayFidelity;
  /** degraded 时「以新消息仅发送可见正文」用的底稿（无隐藏上下文）。 */
  visibleOnly: string;
}

export function replaySubmitTextEx(
  originalSubmitText: string | undefined,
  originalDisplayText: string,
  nextDisplayText: string,
  fallbackSubmitText: string,
): ReplaySubmitOutcome {
  const selected = splitSelectedTextContext(originalSubmitText);
  const originalSubmit = (selected.submitText ?? "").trim();
  const originalDisplay = originalDisplayText.trim();
  const fallbackSubmit = fallbackSubmitText.trim();
  const joinContext = (body: string): string => [body, selected.contextBlock].filter(Boolean).join("\n\n");

  // 选区块防吃（R3「只替换能确认可逆的区间」的选区边界）：原提交带选区标记
  // 但 splitSelectedTextContext 没能拆出完整块（块不在尾部 / 被截断）时，剥头
  // 恢复会把「正文区间」扩到选区块上、编辑稿一替换就丢选区内容——不可证，
  // 停靠。
  const selectionBlockSuspect = originalSubmitText?.includes(SELECTED_TEXT_CONTEXT_OPEN) && !selected.contextBlock;

  const replayed = replaySubmitText(
    selected.submitText,
    originalDisplayText,
    nextDisplayText,
    fallbackSubmitText,
  ).trim();

  // 退化信号：重放产物恰好等于裸底稿，而原提交确含隐藏头（提交≠显示）——
  // 即 §2.4 格 3 / 格 4 的尾部匹配失败形态。原本无隐藏头（提交=显示）时
  // fallback 就是全部内容，仍属 exact。
  const degraded = fallbackSubmit !== "" && replayed === fallbackSubmit && originalSubmit !== "" && originalSubmit !== originalDisplay;
  if (!degraded) {
    if (selectionBlockSuspect && replayed !== originalSubmit) {
      // 尾部匹配失败且选区块拆不出：exact 分支的产物也会丢选区块（replayed
      // 来自 fallback 底稿）——只有直通（replayed=原提交）才安全。
      return { submit: "", fidelity: "degraded", visibleOnly: joinContext(fallbackSubmit) };
    }
    return { submit: joinContext(replayed), fidelity: "exact", visibleOnly: joinContext(fallbackSubmit) };
  }

  if (selectionBlockSuspect) {
    return { submit: "", fidelity: "degraded", visibleOnly: joinContext(fallbackSubmit) };
  }

  // 恢复尝试：剥头部引用段（严格模板 + 互证），正文区间替换为编辑稿。
  const head = parseSubmitHeadRefBlock(originalSubmit, { displayText: originalDisplayText });
  if (!head) {
    return { submit: "", fidelity: "degraded", visibleOnly: joinContext(fallbackSubmit) };
  }
  if (hasTranscriptHeader(head.remainder)) {
    const split = splitTranscriptFromRemainder(head.remainder);
    if (!split) return { submit: "", fidelity: "degraded", visibleOnly: joinContext(fallbackSubmit) };
    // 转录块逐字保留（含 footer 换行）+ footer 后拼编辑稿正文（隐藏引用恰好
    // 一份，A26）。
    const restored = `${[...head.lines].join("\n")}\n\n${split.transcriptPart}${fallbackSubmit}`;
    return { submit: joinContext(restored), fidelity: "restored", visibleOnly: joinContext(fallbackSubmit) };
  }
  const restored = `${[...head.lines].join("\n")}\n\n${fallbackSubmit}`;
  return { submit: joinContext(restored), fidelity: "restored", visibleOnly: joinContext(fallbackSubmit) };
}

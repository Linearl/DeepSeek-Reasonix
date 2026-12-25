import { useContext, useMemo, type ReactNode } from "react";
import { InvocationMetadataContext } from "../lib/invocationDisplayContext";
import { invocationSegmentsFromMessage, type InvocationTextSegment } from "../lib/invocationDisplay";
import { InvocationBadge } from "./InvocationBadge";

// tl2124: the shared badge renderer for the transcript faces tl1947 did NOT
// cover — the ↪ steer notice bubble, the drain-merged fold segments and the
// cross-session (im-source) cards. tl1947 wired the ordinary user row
// (Message.tsx msg__rich-text branch); this component reuses the exact same
// extractor (invocationSegmentsFromMessage) and the exact same badge
// (InvocationBadge variant="message") so every face stays one presentation.
//
// Extraction contract (tl1947 semantics, unchanged):
//   - with a submit pairing (user rows) the display/submit matcher runs first;
//   - without one (steer / forwarded bodies carry no structured submit) the
//     metadata-whitelisted slash fallback applies: only LEADING slash tokens
//     whose name exists in the invocation metadata map badge. A body that
//     starts with a path, an unknown command or has the slash mid-text stays
//     plain text — the whitelist is what keeps forwarded prose from turning
//     into badges.
//
// Zero-diff rule: the component renders a fragment of the caller's existing
// wrapper. With no invocation segment the fragment is the raw text — the same
// DOM the callers shipped before this component existed — so the no-badge
// faces keep their markup and geometry byte-identical.
//
// tl2485: segment→node assembly is exported so the ONE other historical
// assembly point (Message.tsx's conditional msg__rich-text branch, which must
// keep its own container/fold DOM shape) maps through this exact function
// instead of a second JSX copy of the badge map. The tl2124→tl2467 steer
// regression family's root cause was assembly-point drift: every notice-path
// refactor touched one copy and left the other behind. From here on the badge
// map exists ONLY here (tl2124 acceptance: zero direct InvocationBadge call
// sites outside this file on message faces — pinned by
// tl2485-steer-badge-convergence).
export function invocationSegmentsToNode(segments: InvocationTextSegment[]): ReactNode {
  return segments.map((segment, index) => segment.type === "text"
    ? <span key={`text:${segment.start}:${index}`}>{segment.content}</span>
    : (
      <InvocationBadge
        key={`invocation:${segment.invocation.name}:${segment.offset}:${index}`}
        invocation={segment.invocation}
        kind={segment.invocation.kind}
        variant="message"
      />
    ));
}

export function InvocationRichText({ text, submitText }: {
  text: string;
  submitText?: string;
}): ReactNode {
  const invocationMetadata = useContext(InvocationMetadataContext);
  const segments = useMemo(
    () => invocationSegmentsFromMessage(text, submitText, invocationMetadata),
    [text, submitText, invocationMetadata],
  );
  if (!segments.some((segment) => segment.type === "invocation")) {
    return text;
  }
  return invocationSegmentsToNode(segments);
}

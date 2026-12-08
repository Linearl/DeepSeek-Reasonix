import { createContext } from "react";
import type { InvocationMetadataMap } from "./invocationDisplay";

// tl2124: the invocation metadata map (skill/subagent kind + color per command
// name) moved here from Message.tsx so the OTHER transcript faces that can
// carry a slash invocation — the ↪ steer notice (TranscriptCards.SteerCard),
// the drain-merged fold (MergedMessageCard) and the cross-session cards — can
// read the same command metadata without importing Message.tsx (a component
// graph cycle: Message.tsx imports MergedMessageCard). The context is provided
// by Transcript.tsx around the whole transcript surface, so every row renderer
// below it — user rows, steer cards, notice cards, merged folds — sees the
// same map. Message.tsx re-exports this binding to keep its historical import
// face (tests and Transcript.tsx already import it from there) unchanged.
export const InvocationMetadataContext = createContext<InvocationMetadataMap>({});

import { createContext } from "react";
import type { SubagentLiveProgressMap } from "../lib/subagentLiveStream";
import type { JobView } from "../lib/types";
import type { LiveStream } from "../lib/useController";

export const LiveStreamContext = createContext<LiveStream | undefined>(undefined);

export interface SubagentLiveContextValue {
  liveProgress?: SubagentLiveProgressMap;
  activeJobs?: readonly JobView[];
}

export const SubagentLiveContext = createContext<SubagentLiveContextValue | undefined>(undefined);

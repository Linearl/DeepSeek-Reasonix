// Heartbeat task types — mirrors desktop/internal/desktop/heartbeat/engine.go.

export interface HeartbeatRun {
  at: number;      // unix millis execution time
  topicId: string; // topic used/created by this run
  status?: "skipped_precheck"; // absent for submissions, including older history
  reason?: "nonzero" | "timeout" | "error";
}

export interface HeartbeatTask {
  id: string;
  title: string;
  prompt: string;
  interval: string;   // e.g. "5m", "1h", "30s"
  precheck?: string; // read-only built-in marker predicate
  missedRunGraceMinutes?: number; // extra eligible minutes for cron only
  enabled: boolean;
  scope?: string;      // "global" or "project"
  workspaceRoot?: string;
  topicId?: string;
  lastRunAt?: number;  // unix millis
  newConversationEachRun?: boolean; // true = create new topic each run
  reuseSession?: boolean;           // task 437: true = append each run's prompt to the bound conversation (topicId);
                                    // skips while that conversation is busy. Wins over newConversationEachRun.
  runHistory?: HeartbeatRun[];      // recent executions (oldest first)
  createdAt?: number;
  approvalMode?: "ask" | "auto" | "yolo"; // empty defaults to "yolo"
  timeWindowStart?: string; // "HH:MM" — interval tasks only run after this time
  timeWindowEnd?: string;   // "HH:MM" — interval tasks only run before this time
  notifyChannels?: boolean; // true = push to bot channels; false/nil = skip
  goalMode?: boolean;       // #31 keep running until the goal is met instead of one turn
  goalText?: string;        // #31 goal description; empty falls back to prompt
  provider?: string;        // #9070 per-task model override: provider name (optional)
  model?: string;           // #9070 per-task model override: model name; empty keeps the topic's current model
  maxRuns?: number;         // task 327: run-count budget. 0/absent = unlimited (repeating, unchanged);
                            // 1 = single run; N = stop after N. Orthogonal to interval.
  runsUsed?: number;        // task 327: how much of maxRuns has been charged (engine-owned, read-only);
                            // reset to 0 by an explicit re-enable.
  priority?: string;        // tl2172: display label "P0".."P3" for badge/filter/sort; empty/absent
                            // reads as P2 (Go side schemaVersion 5). Never affects scheduling;
                            // unset levels show no badge (quiet default view).
}

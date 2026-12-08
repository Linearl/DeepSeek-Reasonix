// tl2116 — NAS developer notifications & polls frontend client.
// Uses TypeScript module augmentation on AppBindings (same zero-overlap
// pattern as tl2122) to call the single D14 delegate DevNotifyDispatch.

declare module "./bridge" {
  interface AppBindings {
    DevNotifyDispatch(op: string, payloadJSON: string): Promise<string>;
  }
}

export type DevNotificationActionKey = "open_url" | "open_webview" | "set_setting";

export interface DevNotificationAction {
  key: DevNotificationActionKey;
  value: string;
}

export interface DevNotification {
  uuid: string;
  expiresAt?: string;
  title: string;
  content: string;
  accept?: DevNotificationAction;
  dismiss?: string;
}

export interface DevPollOption {
  id: string;
  label: string;
  votes?: number;
}

export interface DevPoll {
  id: string;
  title: string;
  description?: string;
  expiresAt?: string;
  options: DevPollOption[];
  myVote?: string;
}

export interface DevNotifySnapshot {
  enabled: boolean;
  notifications: DevNotification[];
  polls: DevPoll[];
  pendingVotes: Record<string, string>;
  lastFetchedAt?: string;
}

const EMPTY_SNAPSHOT: DevNotifySnapshot = {
  enabled: false,
  notifications: [],
  polls: [],
  pendingVotes: {},
};

const ALLOWED_ACTIONS = new Set<string>(["open_url", "open_webview", "set_setting"]);

function getDispatcher(): ((op: string, payloadJSON: string) => Promise<string>) | null {
  const w = globalThis as unknown as {
    go?: { main?: { App?: { DevNotifyDispatch?: (op: string, payloadJSON: string) => Promise<string> } } };
  };
  const fn = w.go?.main?.App?.DevNotifyDispatch;
  return typeof fn === "function" ? fn : null;
}

function parseSnapshot(raw: string): DevNotifySnapshot {
  try {
    const parsed = JSON.parse(raw) as Partial<DevNotifySnapshot>;
    return {
      enabled: Boolean(parsed.enabled),
      notifications: Array.isArray(parsed.notifications) ? parsed.notifications : [],
      polls: Array.isArray(parsed.polls) ? parsed.polls : [],
      pendingVotes: parsed.pendingVotes && typeof parsed.pendingVotes === "object" ? parsed.pendingVotes : {},
      lastFetchedAt: typeof parsed.lastFetchedAt === "string" ? parsed.lastFetchedAt : undefined,
    };
  } catch {
    return EMPTY_SNAPSHOT;
  }
}

export async function fetchDevNotifySnapshot(): Promise<DevNotifySnapshot> {
  const dispatch = getDispatcher();
  if (!dispatch) return EMPTY_SNAPSHOT;
  try {
    const raw = await dispatch("snapshot", "{}");
    return parseSnapshot(raw);
  } catch {
    // Silent degrade: never throw or pop up errors when backend/NAS is unreachable.
    return EMPTY_SNAPSHOT;
  }
}

export async function markDevNotificationRead(uuid: string): Promise<DevNotifySnapshot> {
  const dispatch = getDispatcher();
  if (!dispatch || !uuid.trim()) return EMPTY_SNAPSHOT;
  try {
    const raw = await dispatch("mark_read", JSON.stringify({ uuid }));
    return parseSnapshot(raw);
  } catch {
    return EMPTY_SNAPSHOT;
  }
}

export async function queueDevPollVote(pollId: string, optionId: string): Promise<DevNotifySnapshot> {
  const dispatch = getDispatcher();
  if (!dispatch || !pollId.trim() || !optionId.trim()) return EMPTY_SNAPSHOT;
  try {
    const raw = await dispatch("queue_vote", JSON.stringify({ poll_id: pollId, option_id: optionId }));
    return parseSnapshot(raw);
  } catch {
    return EMPTY_SNAPSHOT;
  }
}

export interface DevActionExecutors {
  openUrl?: (url: string) => void;
  openWebview?: (url: string) => void;
  setSetting?: (key: string, value: string) => void;
}

/**
 * Executes a closed-allowlist notification action (open_url | open_webview | set_setting).
 * Returns true iff the action passed validation and was dispatched.
 */
export function executeDevNotificationAction(
  action: { key?: string; value?: string } | undefined | null,
  executors: DevActionExecutors,
): boolean {
  if (!action || typeof action.key !== "string" || typeof action.value !== "string") {
    return false;
  }
  const key = action.key.trim();
  const value = action.value.trim();
  if (!ALLOWED_ACTIONS.has(key) || !value) {
    return false;
  }
  if (key === "open_url") {
    if (!/^https?:\/\//i.test(value)) return false;
    executors.openUrl?.(value);
    return true;
  }
  if (key === "open_webview") {
    if (!/^https?:\/\//i.test(value)) return false;
    executors.openWebview?.(value);
    return true;
  }
  if (key === "set_setting") {
    const eq = value.indexOf("=");
    if (eq <= 0) return false;
    const settingKey = value.slice(0, eq).trim();
    const settingVal = value.slice(eq + 1).trim();
    if (!settingKey) return false;
    executors.setSetting?.(settingKey, settingVal);
    return true;
  }
  return false;
}

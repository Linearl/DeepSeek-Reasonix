// tl2097：群聊（channel）展示名覆盖 + 置顶偏好——纯前端 localStorage 层。
//
// 数据层口径（tl2097 立项约束「纯前端零 App 方法」）：channel 实体（collabchannel.
// Channel）的 name 是建群时落库的后端字段，改名/置顶在本件不允许加 App 方法，
// 因此走「展示层覆盖」：后端 name 永远是底座真相源，本模块只存 per-channel 的
// 显示名覆盖与置顶时间戳（与 collabChat.lastTab / tl1441 channelTabs 注册表 /
// 802 未读记账同一模式：localStorage，不进桌面 config 数据面）。
//
// 单一投影点纪律（防双真相源腐化）：所有渲染群名的地方（群列表项 / chathead /
// tab 工作区顶栏 / 详情抽屉 / tab 条投影）一律经 channelDisplayName() 取值，
// 改名只写 setChannelDisplayName() 一处——改一处全处刷新（tl2097 验收 1）。
// 覆盖丢失（存储失败/清档）= 回落后端 name，UI 不空白不报错。
//
// 置顶（tl2097 需求⑤）：主界面会话置顶是 SetTopicPinned(topicId)——channel
// 没有 topicId（独立实体），无法同源复用；按 body「实施时核」结论落本地偏好。
// 排序口径（验收 2a）：置顶的群按置顶时间新→旧排最前；未置顶保持后端列表原
// 相对顺序（稳定排序）；取消置顶即回原位。

const DISPLAY_NAMES_KEY = "reasonix.channelChat.displayNames";
const PINS_KEY = "reasonix.channelChat.pins";

type NameOverrides = Record<string, string>;
type PinMarks = Record<string, number>;

function readOverrides(): NameOverrides {
  try {
    const raw = window.localStorage.getItem(DISPLAY_NAMES_KEY);
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (parsed && typeof parsed === "object" && !(parsed instanceof Array)) {
      const out: NameOverrides = {};
      for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
        const name = typeof v === "string" ? v.trim() : "";
        // 空串/非串覆盖视为无覆盖（改名空值提交 = 取消，与主界面对话改名同款守卫）。
        if (k && name) out[k] = name;
      }
      return out;
    }
  } catch {
    // 损坏的存档按全新处理（零覆盖），绝不阻塞 UI。
  }
  return {};
}

function readPins(): PinMarks {
  try {
    const raw = window.localStorage.getItem(PINS_KEY);
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (parsed && typeof parsed === "object" && !(parsed instanceof Array)) {
      const out: PinMarks = {};
      for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
        const at = Number(v);
        if (k && Number.isFinite(at) && at > 0) out[k] = at;
      }
      return out;
    }
  } catch {
    // 同上：损坏按全新处理。
  }
  return {};
}

function writeKey(key: string, value: unknown): void {
  try {
    window.localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // 私密模式等存储失败只损失覆盖/置顶，不阻塞面板。
  }
}

let namesCache: NameOverrides | null = null;
let pinsCache: PinMarks | null = null;

function names(): NameOverrides {
  if (namesCache === null) namesCache = readOverrides();
  return namesCache;
}

function pins(): PinMarks {
  if (pinsCache === null) pinsCache = readPins();
  return pinsCache;
}

const nameListeners = new Set<() => void>();
const pinListeners = new Set<() => void>();

function notify(set: Set<() => void>): void {
  for (const listener of set) listener();
}

/** 群名的唯一投影点：展示覆盖优先，无覆盖回落后端 name。 */
export function channelDisplayName(channel: { id?: string; name: string }): string {
  const override = channel.id ? names()[channel.id] : undefined;
  return override || channel.name;
}

/**
 * 写展示名覆盖；空/全空白 = 撤销覆盖（回落后端 name，与主界面改名「空名不
 * 提交」同款前端守卫）。unknown id 忽略。
 */
export function setChannelDisplayName(channelId: string, displayName: string | null): void {
  if (!channelId) return;
  const next = typeof displayName === "string" ? displayName.trim() : "";
  const current = { ...names() };
  if (!next) {
    if (!(channelId in current)) return;
    delete current[channelId];
  } else {
    if (current[channelId] === next) return;
    current[channelId] = next;
  }
  namesCache = current;
  writeKey(DISPLAY_NAMES_KEY, current);
  notify(nameListeners);
}

/** 置顶时间戳（0 = 未置顶）。 */
export function channelPinAt(channelId: string): number {
  return channelId ? pins()[channelId] ?? 0 : 0;
}

export function setChannelPinned(channelId: string, pinned: boolean): void {
  if (!channelId) return;
  const current = { ...pins() };
  if (pinned) {
    current[channelId] = Date.now();
  } else {
    if (!(channelId in current)) return;
    delete current[channelId];
  }
  pinsCache = current;
  writeKey(PINS_KEY, current);
  notify(pinListeners);
}

/** 展示名覆盖变更订阅（返回退订函数）。渲染面经此即时刷新。 */
export function onChannelDisplayNamesChange(cb: () => void): () => void {
  nameListeners.add(cb);
  return () => nameListeners.delete(cb);
}

/** 置顶变更订阅（返回退订函数）。 */
export function onChannelPinsChange(cb: () => void): () => void {
  pinListeners.add(cb);
  return () => pinListeners.delete(cb);
}

/**
 * 置顶优先的稳定排序比较器：置顶按时间新→旧在前，未置顶保持原相对顺序
 * （Array.prototype.sort 稳定，比较器对未置顶对恒 0）。验收 2a 口径。
 */
export function compareChannelPinOrder<T extends { id: string }>(a: T, b: T): number {
  const pa = channelPinAt(a.id);
  const pb = channelPinAt(b.id);
  if (pa && pb) return pb - pa;
  if (pa) return -1;
  if (pb) return 1;
  return 0;
}

/** 测试隔离：清模块缓存（不触 localStorage——测试各自管理自己的存储域）。 */
export function resetChannelChatOverridesCacheForTests(): void {
  namesCache = null;
  pinsCache = null;
}

// tl1953 r2: 子代理回放独立 tab 的前端注册表。
//
// 口径（用户 20261203 16:0x 定调）：「类似 zcode，子代理显示在独立标签页」——
// tl1664 原验收「主区新开 tab 显示该子代理回放」此前走样成主 pane 内容替换
// （primarySubagentReplay 顶掉主转录 + Composer 只读），主对话被占用。r2 修向 =
// 回放开独立 tab，不占主对话 tab。
//
// 实现完全复用 tl1441 群聊 tab 的「前端伪实体」形态（channelTabStore 同型）：
//   - 注册表 = 本模块（open 列表 + activeId，localStorage 持久化，重启恢复）；
//   - tab 条展示 = mergeSubagentReplayTabMetas 把注册表投影成 TabMeta 形状，
//     追加在会话/群聊 tab 之后（id 前缀 `subagent-replay:` 是全部接线判别锚）；
//   - App 侧拦截 onTabChange/onTabClose/onTabsClose/onTabsReorder 中带前缀的
//     id，路由到本模块，不碰后端 SwitchTab/CloseTab；
//   - 激活态是「显示面」开关：Go 侧活动会话 tab 不变（会话机器零扰动），主区
//     以叠层渲染 SubagentReplayTab（channel workspace 同位面先例）。
//
// 身份键：`ref + "@" + sessionPath`——子代理 ref 是后端生成的 `sa_*`（不含
// `@`），放键前段，按首个 `@` 切分可逆（sessionPath 含 `@` 也不串）；同键
// 重复打开 = 聚焦已有 tab，不重开。sessionPath 进键的原因：ref 只在父会话内
// 唯一，跨会话同 ref 不许串台。
//
// 纯前端、零新后端；localStorage 失败（私密模式等）只影响「重启恢复」，
// 不阻塞开 tab。

import type { TabMeta } from "./types";

/** 一个打开中的子代理回放 tab：身份 = 父会话路径 + 子代理 ref。 */
export interface SubagentReplayTabEntry {
  sessionPath: string;
  ref: string;
  /** 打开时刻的行标题（tab 条展示用；内容面标题以回放面实时解析为准）。 */
  title: string;
  /** 打开时刻的运行态快照（tab 条 running 点；内容面以目录合成为准）。 */
  running: boolean;
}

/** 子代理回放 tab 的 id 前缀——全部接线（strip/关闭/激活/分流）的判别锚。 */
export const SUBAGENT_REPLAY_TAB_ID_PREFIX = "subagent-replay:";

/** 身份键（不含前缀）：ref 在前、sessionPath 在后，以首个 `@` 分隔（ref 不含 `@`）。 */
export function subagentReplayTabKey(sessionPath: string, ref: string): string {
  return `${ref}@${sessionPath}`;
}

export function subagentReplayTabId(sessionPath: string, ref: string): string {
  return `${SUBAGENT_REPLAY_TAB_ID_PREFIX}${subagentReplayTabKey(sessionPath, ref)}`;
}

export function isSubagentReplayTabId(id: string | undefined | null): boolean {
  return typeof id === "string" && id.startsWith(SUBAGENT_REPLAY_TAB_ID_PREFIX);
}

/** id →（sessionPath, ref）；非本族 id 返回 null。ref 在键前段且不含 `@`，切首个 `@` 可逆。 */
export function subagentReplayTargetFromTabId(id: string): { sessionPath: string; ref: string } | null {
  if (!isSubagentReplayTabId(id)) return null;
  const key = id.slice(SUBAGENT_REPLAY_TAB_ID_PREFIX.length);
  const at = key.indexOf("@");
  if (at <= 0) return null;
  const ref = key.slice(0, at);
  const sessionPath = key.slice(at + 1);
  if (!ref || !sessionPath) return null;
  return { sessionPath, ref };
}

const OPEN_STORE_KEY = "reasonix.subagentReplayTabs.open";
const ACTIVE_STORE_KEY = "reasonix.subagentReplayTabs.active";

function loadOpenEntries(): SubagentReplayTabEntry[] {
  try {
    const raw = window.localStorage.getItem(OPEN_STORE_KEY);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const out: SubagentReplayTabEntry[] = [];
    for (const item of parsed) {
      if (!item || typeof item !== "object") continue;
      const record = item as Record<string, unknown>;
      const sessionPath = String(record.sessionPath ?? "");
      const ref = String(record.ref ?? "");
      if (!sessionPath || !ref) continue;
      out.push({
        sessionPath,
        ref,
        title: typeof record.title === "string" && record.title ? record.title : ref,
        running: record.running === true,
      });
    }
    return out;
  } catch {
    return []; // 损坏存档按全新处理，绝不阻塞开 tab
  }
}

function saveOpenEntries(entries: SubagentReplayTabEntry[]): void {
  try {
    window.localStorage.setItem(OPEN_STORE_KEY, JSON.stringify(entries));
  } catch {
    // 私密模式等存储失败只影响重启恢复，不阻塞。
  }
}

function saveActiveId(id: string | null): void {
  try {
    if (id) window.localStorage.setItem(ACTIVE_STORE_KEY, id);
    else window.localStorage.removeItem(ACTIVE_STORE_KEY);
  } catch {
    // 同上：只影响恢复，不阻塞。
  }
}

let openEntries: SubagentReplayTabEntry[] = typeof window === "undefined" ? [] : loadOpenEntries();
let activeReplayTabId: string | null = typeof window === "undefined" ? null : (() => {
  try {
    const id = window.localStorage.getItem(ACTIVE_STORE_KEY);
    // 恢复校验：active 指向已不存在的 tab = 视为无激活（open 列表为准）。
    return id && isSubagentReplayTabId(id) && openEntries.some((e) => subagentReplayTabId(e.sessionPath, e.ref) === id) ? id : null;
  } catch {
    return null;
  }
})();

const listeners = new Set<() => void>();

function notify(): void {
  for (const listener of listeners) listener();
}

export function loadOpenSubagentReplayTabs(): SubagentReplayTabEntry[] {
  return openEntries;
}

export function loadActiveSubagentReplayTabId(): string | null {
  return activeReplayTabId;
}

export function onSubagentReplayTabsChange(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/**
 * 打开（或复用已打开的）子代理回放 tab。同一 (sessionPath, ref) 重复点开 =
 * 聚焦已有 tab 并刷新快照（标题/运行态），不重开一串；activate 缺省 = 打开即
 * 激活（tl1664 口径：点「在主区打开」即看到回放）。
 */
export function openSubagentReplayTab(entry: SubagentReplayTabEntry, options: { activate?: boolean } = {}): void {
  const sessionPath = entry.sessionPath.trim();
  const ref = entry.ref.trim();
  if (!sessionPath || !ref) return;
  const id = subagentReplayTabId(sessionPath, ref);
  const existing = openEntries.find((e) => subagentReplayTabId(e.sessionPath, e.ref) === id);
  let changed = false;
  if (existing) {
    // 快照刷新：标题/运行态以最新一次点开为准（内容面另有自己的目录合成）。
    const next: SubagentReplayTabEntry = { ...existing, title: entry.title || existing.title, running: entry.running };
    if (next.title !== existing.title || next.running !== existing.running) changed = true;
    openEntries = openEntries.map((e) => (e === existing ? next : e));
  } else {
    openEntries = [...openEntries, { sessionPath, ref, title: entry.title || ref, running: entry.running }];
    changed = true;
  }
  if (changed) saveOpenEntries(openEntries);
  if (options.activate !== false) {
    activeReplayTabId = id;
    saveActiveId(activeReplayTabId);
  }
  notify();
}

/** 批量关闭；关闭激活 tab 后激活态清空（回退显示会话工作区，其余 tab 保留）。 */
export function closeSubagentReplayTabs(ids: string[]): void {
  const targets = new Set(ids.filter((id) => isSubagentReplayTabId(id)));
  if (targets.size === 0) return;
  const next = openEntries.filter((e) => !targets.has(subagentReplayTabId(e.sessionPath, e.ref)));
  if (next.length === openEntries.length) return;
  openEntries = next;
  saveOpenEntries(openEntries);
  if (activeReplayTabId && targets.has(activeReplayTabId)) {
    activeReplayTabId = null;
    saveActiveId(null);
  }
  notify();
}

/** 激活/取消激活（null = 回会话工作区，tab 保留在条上）。 */
export function activateSubagentReplayTab(id: string | null): void {
  if (id !== null && !isSubagentReplayTabId(id)) return;
  if (id && !openEntries.some((e) => subagentReplayTabId(e.sessionPath, e.ref) === id)) return;
  if (activeReplayTabId === id) return;
  activeReplayTabId = id;
  saveActiveId(id);
  notify();
}

// ── TabMeta 投影（tab 条/概览面板消费的「同型实体」形状）──────────────────

/**
 * 子代理回放 tab 的 TabMeta 形状投影（channelTabMeta 同型契约）：
 *   - id = `subagent-replay:<ref>@<sessionPath>`（App 层按前缀分流）；
 *   - scope = "subagent-replay"（会话/文件/群聊投影都不命中，样式可判别）；
 *   - topicTitle = 打开时刻的行标题（tabDisplayTitle / 概览面板直接消费）；
 *   - 无 sessionPath/topicId/runtime —— 会话专属机器（预取/hydration/租约）
 *     对伪实体天然 no-op（prefetchTabTranscript 的 sessionPath 空串守卫等）；
 *     回放自身的读桥走内容面 props（onReadSubagent），与 tab 机器无关。
 */
export function subagentReplayTabMeta(entry: SubagentReplayTabEntry, active: boolean): TabMeta {
  return {
    id: subagentReplayTabId(entry.sessionPath, entry.ref),
    scope: "subagent-replay",
    workspaceRoot: "",
    workspaceName: "",
    topicId: "",
    topicTitle: entry.title,
    label: "",
    ready: true,
    running: entry.running,
    mode: "normal",
    active,
  } as TabMeta;
}

/**
 * tab 列表 ∪ 子代理回放伪实体（追加在尾部，回放 tab 不参与会话排序）。
 * 纯函数：tab 条与概览面板共用同一投影，杜绝两处漂移。
 */
export function mergeSubagentReplayTabMetas(
  tabs: TabMeta[],
  entries: SubagentReplayTabEntry[],
  activeReplayTabIdValue: string | null,
): TabMeta[] {
  if (entries.length === 0) return tabs;
  const replayMetas = entries.map((entry) => subagentReplayTabMeta(entry, subagentReplayTabId(entry.sessionPath, entry.ref) === activeReplayTabIdValue));
  return [...tabs, ...replayMetas];
}

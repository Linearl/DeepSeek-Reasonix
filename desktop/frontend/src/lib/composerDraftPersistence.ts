// Cross-restart persistence for composer drafts (#9580).
//
// The per-session draft switching (#5158) lives in Composer's
// draftsBySessionRef, which is component memory only — closing the app loses
// every unsent draft. This module is the cold-start layer: the same draftKey
// (composerDraftKeyForTab) maps to the persisted draft in localStorage,
// written debounced on every edit and read when a session's draft is first
// restored. Persisted fields cover what a restart can faithfully restore:
// text, pasted text blocks, file attachments (path only — previewUrl is
// regenerated on demand), attachment dedup keys, and workspace refs.
// Guidance queues / submit flags stay runtime-only. Every storage error
// degrades to the previous in-memory behavior.

import { reportFrontendLog } from "./frontendLog";

const STORAGE_KEY = "composer:drafts:v1";
const MAX_PERSISTED_BYTES = 256 * 1024; // per-draft JSON budget
const DEBOUNCE_MS = 150;

// tl2409 批 A（R10）：引用条目随草稿持久化的最小信息面。只存恢复所需
// 字段（类型/编号/身份/标题/必要显示字段），不持久化转录全文；旧版本读
// 到未知字段按 JSON.parse 语义自然忽略，双向兼容。
export type PersistedReferenceEntry = {
  kind?: string;
  slot?: number;
  contactId?: string;
  topicId?: string;
  title?: string;
  purpose?: string;
  open?: boolean;
  refId?: string;
  groupId?: string;
  groupTitle?: string;
  projectName?: string;
  projectRoot?: string;
  contactState?: string;
};

export type PersistedComposerDraft = {
  text: string;
  pastedBlocks: { label: string; text: string }[];
  attachments: { path: string; displayName?: string }[];
  attachmentDedupKeys: Record<string, { hash: string; source: string }>;
  workspaceRefs: { path: string; isDir?: boolean }[];
  referenceEntries: PersistedReferenceEntry[];
};

type PersistedDrafts = Record<string, PersistedComposerDraft>;

let flushTimer: number | null = null;
let pendingWrites: PersistedDrafts | null = null;

// flushNow writes pending draft edits immediately. Wired to pagehide so a
// window closed right after typing still keeps the last input (#9580).
function flushNow(): void {
	if (flushTimer !== null) {
		window.clearTimeout(flushTimer);
		flushTimer = null;
	}
	if (pendingWrites === null) return;
	writeAll(pendingWrites);
	pendingWrites = null;
}

// A closed WebView never fires the debounce; pagehide/visibilitychange are
// the last reliable moments to flush.
if (typeof window !== "undefined") {
	window.addEventListener("pagehide", flushNow);
	document.addEventListener("visibilitychange", () => {
		if (document.visibilityState === "hidden") flushNow();
	});
}

function readAll(): PersistedDrafts {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as PersistedDrafts;
    return parsed && typeof parsed === "object" ? parsed : {};
  } catch {
    // A corrupt or unreadable store silently empties every draft. Worth a line: the drafts
    // vanish on restart and nothing else explains why.
    reportFrontendLog("draft", "persisted drafts unreadable", "falling back to empty", "warn");
    return {};
  }
}

function writeAll(drafts: PersistedDrafts): boolean {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(drafts));
    return true;
  } catch {
    // Quota exceeded or storage unavailable — degrade to memory-only drafts. The degradation
    // is invisible until the text is gone, so record the failure rather than letting the user
    // discover it as lost work.
    reportFrontendLog("draft", "draft write failed, drafts are memory-only", "quota or storage unavailable", "warn");
    return false;
  }
}

// Task 318.3 → tl2053 B2（用户图6「所有选项常开」）：跨重启持久化撤开关恒开
// ——`persistenceEnabled` gate 与其 false 分支（load 返回 null / persist 早退）
// 随「输入与选区」页整页移除退役；「存储异常自动降级为纯内存」保底保留
// （readAll/writeAll 的 catch 降级即保底，不改后端持久化机制本身）。

// loadPersistedReferenceEntries：逐项形态闸——非对象项丢弃、slot 非正数
// 丢弃、字段形态不符丢弃该字段。恢复侧（Composer）再做 kind/slot 补齐。
function loadPersistedReferenceEntries(value: unknown): PersistedReferenceEntry[] {
  if (!Array.isArray(value)) return [];
  const entries: PersistedReferenceEntry[] = [];
  for (const item of value) {
    if (!item || typeof item !== "object" || Array.isArray(item)) continue;
    const raw = item as Record<string, unknown>;
    const slot = typeof raw.slot === "number" && Number.isInteger(raw.slot) && raw.slot > 0 ? raw.slot : undefined;
    if (slot === undefined) continue;
    const entry: PersistedReferenceEntry = { slot };
    if (typeof raw.kind === "string") entry.kind = raw.kind;
    if (typeof raw.contactId === "string") entry.contactId = raw.contactId;
    if (typeof raw.topicId === "string") entry.topicId = raw.topicId;
    if (typeof raw.title === "string") entry.title = raw.title;
    if (typeof raw.purpose === "string") entry.purpose = raw.purpose;
    if (typeof raw.open === "boolean") entry.open = raw.open;
    if (typeof raw.refId === "string") entry.refId = raw.refId;
    if (typeof raw.groupId === "string") entry.groupId = raw.groupId;
    if (typeof raw.groupTitle === "string") entry.groupTitle = raw.groupTitle;
    if (typeof raw.projectName === "string") entry.projectName = raw.projectName;
    if (typeof raw.projectRoot === "string") entry.projectRoot = raw.projectRoot;
    if (typeof raw.contactState === "string") entry.contactState = raw.contactState;
    entries.push(entry);
  }
  return entries;
}

export function loadPersistedComposerDraft(draftKey: string): PersistedComposerDraft | null {
  if (!draftKey) return null;
  const draft = readAll()[draftKey];
  if (!draft || typeof draft !== "object") return null;
  return {
    text: typeof draft.text === "string" ? draft.text : "",
    pastedBlocks: Array.isArray(draft.pastedBlocks) ? draft.pastedBlocks : [],
    attachments: Array.isArray(draft.attachments) ? draft.attachments : [],
    attachmentDedupKeys:
      draft.attachmentDedupKeys && typeof draft.attachmentDedupKeys === "object"
        ? draft.attachmentDedupKeys
        : {},
    workspaceRefs: Array.isArray(draft.workspaceRefs) ? draft.workspaceRefs : [],
    referenceEntries: loadPersistedReferenceEntries(draft.referenceEntries),
  };
}

function normalize(draft: PersistedComposerDraft): PersistedComposerDraft {
  return {
    text: draft.text,
    pastedBlocks: draft.pastedBlocks ?? [],
    attachments: (draft.attachments ?? []).map((a) => ({
      path: a.path,
      ...(a.displayName ? { displayName: a.displayName } : {}),
    })),
    attachmentDedupKeys: draft.attachmentDedupKeys ?? {},
    workspaceRefs: draft.workspaceRefs ?? [],
    // tl2409（R10）：纯引用草稿也算非空——empty 判定纳入 referenceEntries。
    referenceEntries: draft.referenceEntries ?? [],
  };
}

// tl2612：受理清空与草稿落盘竞态——已受理提交的代次守卫。受理成功即旧稿
// 持久化生命的终点：失效由 invalidatePersistedComposerDraftForSubmitted 同步
// 完成（不等当前会话 effect 的 150ms 防抖、不等 pagehide/隐藏 flush、不要求
// 该会话此刻 active），并按提交时的持久化形态指纹登记守卫。其后到达的同指纹
// 写（迟到防抖写、切走旧快照写、退出 flush）一律整体丢弃；异指纹写（受理后
// 的空写、用户新输入）解除守卫正常落盘。守卫只作用于单个 key——没有全局
// 清空，也没有整表覆盖，他 key 的挂起写不受影响。
const invalidatedSubmissions = new Map<string, string>();

function persistedDraftFingerprint(clean: PersistedComposerDraft): string {
  return JSON.stringify(clean);
}

// invalidatePersistedComposerDraftForSubmitted：受理清空时使该 key 的持久化
// 旧稿立即失效。删除复用 deletePersistedComposerDraft 的合并语义（取消挂起
// 防抖 timer、把 key 从 pendingWrites 摘除、同步写盘）；登记必须在删除之后
// ——删除本身的空写若先命中守卫会把守卫当场解除。
export function invalidatePersistedComposerDraftForSubmitted(
  draftKey: string,
  submitted: PersistedComposerDraft,
): void {
  if (!draftKey) return;
  deletePersistedComposerDraft(draftKey);
  invalidatedSubmissions.set(draftKey, persistedDraftFingerprint(normalize(submitted)));
}

export function persistComposerDraft(draftKey: string, draft: PersistedComposerDraft, immediate = false): void {
  if (!draftKey) return;
  const clean = normalize(draft);
  // tl2612：受理守卫在触碰 flushTimer/pendingWrites 之前判定——守卫早退不得
  // 取消挂起 timer 或合并挂起表，否则他 key 的挂起写会随之丢失。
  const invalidated = invalidatedSubmissions.get(draftKey);
  if (invalidated !== undefined) {
    if (persistedDraftFingerprint(clean) === invalidated) return;
    invalidatedSubmissions.delete(draftKey);
  }
  if (flushTimer !== null) {
    window.clearTimeout(flushTimer);
    flushTimer = null;
  }
  const drafts = pendingWrites ?? readAll();
  pendingWrites = drafts;
  const empty =
    clean.text === "" && clean.pastedBlocks.length === 0 && clean.attachments.length === 0
      && clean.workspaceRefs.length === 0 && clean.referenceEntries.length === 0;
  if (empty || JSON.stringify(clean).length > MAX_PERSISTED_BYTES) {
    // Sent/emptied drafts and oversize drafts are not persisted. The oversize case is the one
    // worth recording: the text was typed, no error was shown, and it will not come back.
    if (!empty) {
      reportFrontendLog("draft", "oversize draft not persisted", `key=${draftKey} limit=${MAX_PERSISTED_BYTES}`, "warn");
    }
    delete drafts[draftKey];
  } else {
    drafts[draftKey] = clean;
  }
  if (immediate) {
    pendingWrites = null;
    writeAll(drafts);
    return;
  }
  flushTimer = window.setTimeout(() => {
    flushTimer = null;
    if (pendingWrites === null) return;
    writeAll(pendingWrites);
    pendingWrites = null;
  }, DEBOUNCE_MS);
}

export function deletePersistedComposerDraft(draftKey: string): void {
  if (!draftKey) return;
  persistComposerDraft(
    draftKey,
    { text: "", pastedBlocks: [], attachments: [], attachmentDedupKeys: {}, workspaceRefs: [], referenceEntries: [] },
    true,
  );
}

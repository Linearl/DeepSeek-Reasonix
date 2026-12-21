import { useEffect, useMemo, useRef, useState } from "react";
import { FileText, Folder } from "lucide-react";
import { asArray } from "../lib/array";
import { filterAtMatches } from "../lib/atMatches";
import { app } from "../lib/bridge";
import { activeRefTokenAt, escapeRefPath, unescapeRefPath, type ActiveRefTokenRange } from "../lib/refToken";
import type { DirEntry } from "../lib/types";
import { VirtualMenu } from "./VirtualMenu";

const FILE_REF_SEARCH_CACHE_TTL_MS = 5000;

type FileRefSearchCacheEntry = {
  entries: DirEntry[];
  cachedAt: number;
};

// dirEntrySubmitPath returns the real filesystem path for a picked entry. The
// typed atDir may carry backslash-escaped spaces (the @token grammar), so it
// is unescaped before joining with the entry name.
export function dirEntrySubmitPath(entry: DirEntry, atDir: string): string {
  return entry.path || unescapeRefPath(atDir) + entry.name;
}

export function dirEntryMenuLabel(entry: DirEntry): string {
  return entry.displayName || entry.name;
}

function fileReferenceItemKey(entry: DirEntry): string {
  return (entry.isDir ? "d:" : "f:") + (entry.path || entry.name);
}

// lastPathSeparatorIndex finds the final path separator in an @token: "/"
// always separates; "\" separates too so Windows absolute forms (@D:\ ,
// @D:\1.workspace\) resolve to directory browsing (tl2214 R2) — except a
// "\ " / "\t" escape pair, which the ref-token grammar keeps inside one
// token, so "@my\ folder" stays a bare search fragment.
function lastPathSeparatorIndex(raw: string): number {
  let last = -1;
  for (let i = 0; i < raw.length; i++) {
    const ch = raw[i];
    if (ch === "/") {
      last = i;
    } else if (ch === "\\" && raw[i + 1] !== " " && raw[i + 1] !== "\t") {
      last = i;
    }
  }
  return last;
}

// tl2409 批 A（R6b/c）：token 不再以全文末尾为条件——以光标处（caret）
// 为锚，返回 token 起止位置（range）。caret 缺省=全文末尾（与旧行为逐字
// 兼容的调用形态）。后接空白/换行也可触发（activeRefTokenAt 内剥尾空白）。
// 识别与替换共用 range，替换按起止切片，禁长度倒推。
export function activeFileReferenceToken(
  text: string,
  caret?: number,
): ({ raw: string; dir: string; frag: string } & ActiveRefTokenRange) | null {
  const range = activeRefTokenAt(text, caret ?? text.length);
  if (!range) return null;
  const raw = range.raw;
  const slash = lastPathSeparatorIndex(raw);
  return {
    raw,
    start: range.start,
    end: range.end,
    dir: slash >= 0 ? raw.slice(0, slash + 1) : "",
    frag: unescapeRefPath(slash >= 0 ? raw.slice(slash + 1) : raw).toLowerCase(),
  };
}

// pickInlineFileReference replaces the typed token with an inline @reference.
// tl2409（R6c）：按 token 起止位置切片替换——只动 [start, end)，前后文本
// 逐字保留（含 token 之后的空格与换行）；不再从全文长度倒推 @ 位置。
// Whitespace in the path is escaped so the ref survives @-token parsing on
// submit (the control layer unescapes it back to the real path).
export function pickInlineFileReference(
  text: string,
  token: ActiveRefTokenRange | null,
  atDir: string,
  entry: DirEntry,
): string {
  const start = token?.start ?? text.length;
  const end = token?.end ?? text.length;
  const prefix = text.slice(0, Math.max(0, Math.min(start, text.length)));
  const suffix = text.slice(Math.max(start, Math.min(end, text.length)));
  const refPath = dirEntrySubmitPath(entry, atDir);
  return prefix + "@" + escapeRefPath(refPath) + (entry.isDir ? "/" : " ") + suffix;
}

export function insertTextAtSelection(
  value: string,
  insert: string,
  selectionStart = value.length,
  selectionEnd = selectionStart,
): { value: string; caret: number } {
  const before = value.slice(0, selectionStart);
  const after = value.slice(selectionEnd);
  const needsLeadingSpace = before.length > 0 && !/\s$/.test(before) && !/^\s/.test(insert);
  const needsTrailingSpace = after.length > 0 && !/\s$/.test(insert) && !/^\s/.test(after);
  const text = `${needsLeadingSpace ? " " : ""}${insert}${needsTrailingSpace ? " " : ""}`;
  const next = before + text + after;
  return { value: next, caret: before.length + text.length };
}

export function useFileReferenceMenu(text: string, cwd?: string, tabId?: string, workspaceScopeKey?: string) {
  const token = useMemo(() => activeFileReferenceToken(text), [text]);
  const atRaw = token?.raw ?? null;
  const atDir = token?.dir ?? "";
  const atFrag = token?.frag ?? "";
  const [entries, setEntries] = useState<DirEntry[]>([]);
  const [searchEntries, setSearchEntries] = useState<DirEntry[]>([]);
  const [active, setActive] = useState(0);
  const [dismissed, setDismissed] = useState(false);
  const dirCache = useRef<Record<string, DirEntry[]>>({});
  const searchCache = useRef<Record<string, FileRefSearchCacheEntry>>({});
  const fileRefTabId = tabId ?? "";
  const fileRefScopeKey = workspaceScopeKey ?? `${fileRefTabId}\u0000${cwd ?? ""}`;
  const prevFileRefScopeRef = useRef(fileRefScopeKey);

  useEffect(() => {
    if (prevFileRefScopeRef.current === fileRefScopeKey) return;
    prevFileRefScopeRef.current = fileRefScopeKey;
    dirCache.current = {};
    searchCache.current = {};
    setEntries([]);
    setSearchEntries([]);
    setActive(0);
    setDismissed(false);
  }, [fileRefScopeKey]);

  useEffect(() => {
    setActive(0);
    setDismissed(false);
  }, [atRaw]);

  useEffect(() => {
    if (atRaw === null) return;
    const cached = dirCache.current[atDir];
    if (cached) {
      setEntries(cached);
    } else {
      setEntries([]);
    }
    let live = true;
    app
      .ListDirForTab(fileRefTabId, unescapeRefPath(atDir))
      .then((next) => {
        const list = asArray(next);
        if (!live) return;
        dirCache.current[atDir] = list;
        setEntries(list);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [atRaw === null, atDir, fileRefScopeKey, fileRefTabId]);

  useEffect(() => {
    if (atRaw === null || atDir !== "" || atFrag === "") {
      setSearchEntries([]);
      return;
    }
    const cached = searchCache.current[atFrag];
    if (cached) {
      setSearchEntries(cached.entries);
      if (Date.now() - cached.cachedAt < FILE_REF_SEARCH_CACHE_TTL_MS) return;
    } else {
      setSearchEntries([]);
    }
    let live = true;
    app
      .SearchFileRefsForTab(fileRefTabId, atFrag)
      .then((next) => {
        const list = asArray(next);
        if (!live) return;
        searchCache.current[atFrag] = { entries: list, cachedAt: Date.now() };
        setSearchEntries(list);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [atRaw === null, atDir, atFrag, fileRefScopeKey, fileRefTabId]);

  const items = useMemo(() => {
    if (atRaw === null) return [];
    return filterAtMatches(entries, searchEntries, atFrag);
  }, [atRaw, atFrag, entries, searchEntries]);

  useEffect(() => {
    const maxIdx = Math.max(0, items.length - 1);
    setActive((prev) => (prev > maxIdx ? 0 : prev));
  }, [items.length]);

  return {
    atRaw,
    atDir,
    // tl2409（R6c）：token 起止位置随 hook 返回——消费方按范围切片替换。
    tokenRange: token ? { start: token.start, end: token.end, raw: token.raw } : null,
    items,
    active,
    setActive,
    count: atRaw !== null && !dismissed ? items.length : 0,
    open: atRaw !== null && !dismissed,
    dismiss: () => setDismissed(true),
  };
}

export function FileReferenceMenu({
  items,
  activeIndex,
  onPick,
  onHover,
  emptyDirHint,
}: {
  items: DirEntry[];
  activeIndex: number;
  onPick: (entry: DirEntry) => void;
  onHover: (index: number) => void;
  // tl2214 R2: rendered instead of an empty panel when the token is a
  // directory form (@D:\) but the listing came back empty — 空列表禁止静默.
  // Bare-name search callers omit it and keep the existing no-panel behavior.
  emptyDirHint?: string;
}) {
  if (items.length === 0 && emptyDirHint) {
    return (
      <div className="slashmenu" role="listbox">
        <div className="slashmenu__item slashmenu__item--empty">
          <Folder size={13} className="filemenu__icon filemenu__icon--dir" />
          <span className="slashmenu__name">{emptyDirHint}</span>
        </div>
      </div>
    );
  }
  const renderEntry = (entry: DirEntry, index: number) => (
    <button
      role="option"
      aria-selected={index === activeIndex}
      className={`slashmenu__item ${index === activeIndex ? "slashmenu__item--active" : ""}`}
      onMouseDown={(event) => {
        event.preventDefault();
        onPick(entry);
      }}
      onMouseMove={() => onHover(index)}
    >
      {entry.isDir ? (
        <Folder size={13} className="filemenu__icon filemenu__icon--dir" />
      ) : (
        <FileText size={13} className="filemenu__icon" />
      )}
      <span className="slashmenu__name slashmenu__name--file">
        {dirEntryMenuLabel(entry)}
        {entry.isDir ? "/" : ""}
      </span>
    </button>
  );

  if (typeof ResizeObserver === "undefined") {
    return (
      <div className="slashmenu" role="listbox">
        {items.map((entry, index) => (
          <div key={fileReferenceItemKey(entry)}>
            {renderEntry(entry, index)}
          </div>
        ))}
      </div>
    );
  }

  return (
    <VirtualMenu
      items={items}
      activeIndex={activeIndex}
      itemKey={fileReferenceItemKey}
      renderItem={renderEntry}
    />
  );
}

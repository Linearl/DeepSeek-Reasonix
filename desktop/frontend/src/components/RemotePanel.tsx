import { useAppNavigationStore } from "../store/appNavigation";
import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";

import { app } from "../lib/bridge";
import { createSafeMeasureElement, createSafeObserveElementRect } from "../lib/virtualViewport";
import { formatActionError } from "../lib/actionErrors";
import { useT } from "../lib/i18n";
import { isRemoteDegradedWarning, isRemoteDirUnavailable, isRemoteTerminalFailure, remoteConnectionErrorSummaryKey } from "../lib/remoteErrors";
import { resolveRemoteWorkspace } from "../lib/remoteWorkspace";
import { publishNavigationIntent } from "../lib/useNavigationIntentFence";
import { useRemoteStore, type RemoteExplorerTab } from "../store/remote";
import type { RemoteDirEntry, RemoteDirPageView, RemoteFileInfoView, RemoteFilePreview, RemoteForwardView } from "../lib/types";
import { useToast } from "../lib/toast";
import { Download, FileQuestion, RefreshCw } from "lucide-react";
import { CodeViewer } from "./CodeViewer";
import { FloatingMenu, FloatingMenuItems, type FloatingMenuItem } from "./FloatingMenu";
import { RemoteStatusChip } from "./RemoteHostsPage";
import { formatBytes } from "../lib/format";

const EMPTY_REMOTE_FORWARDS: RemoteForwardView[] = [];

/** RemotePanel is the right-dock remote work surface: a host header with
 *  Files / Ports / Server tabs. */
export function RemotePanel({ onClose }: { onClose: () => void }) {
  const t = useT();
  const hostId = useRemoteStore((s) => s.explorerHostId);
  const host = useRemoteStore((s) => s.hosts.find((item) => item.id === hostId));
  const tab = useRemoteStore((s) => s.explorerTab);
  const setTab = useRemoteStore((s) => s.setExplorerTab);
  const status = useRemoteStore((s) => (hostId ? s.statuses[hostId] : undefined));
  const setSettingsTarget = useAppNavigationStore((s) => s.setSettingsTarget);

  if (!hostId) return null;
  const connected = status?.state === "connected" || status?.state === "degraded";
  const busy = status?.state === "connecting" || status?.state === "reconnecting" || status?.state === "pending_hostkey" || status?.state === "pending_secret";
  const terminalFailure = isRemoteTerminalFailure(status);
  const degradedWarning = isRemoteDegradedWarning(status);
  const target = host ? `${host.user ? `${host.user}@` : ""}${host.host}${host.port && host.port !== 22 ? `:${host.port}` : ""}` : hostId;

  return (
    <section className="remote-panel" aria-label={t("remote.explorer")}>
      <header className="remote-panel__header">
        <span className="remote-panel__host-copy">
          <span className="remote-panel__host">{host?.label || hostId}</span>
          <span className="remote-panel__target">{target}</span>
        </span>
        <RemoteStatusChip state={status?.state ?? "stopped"} />
        <div className="remote-panel__header-actions">
          {connected ? (
            <button className="btn btn--secondary btn--small" onClick={() => void app.DisconnectRemoteHost(hostId).catch(() => {})}>
              {t("remote.disconnect")}
            </button>
          ) : (
            <button className="btn btn--small btn--primary" disabled={busy} onClick={() => void app.ConnectRemoteHost(hostId).catch(() => {})}>
              {busy ? t(`remote.status.${status?.state ?? "connecting"}`) : t("remote.connect")}
            </button>
          )}
          <button className="btn btn--secondary" onClick={() => setSettingsTarget("remote")}>
            {t("remote.manageHosts")}
          </button>
          <button className="btn btn--ghost" onClick={onClose} aria-label={t("rightDock.collapse")}>
            ×
          </button>
        </div>
      </header>

      {(terminalFailure || degradedWarning) && status && (
        <div className={`remote-panel__error-banner ${degradedWarning ? "remote-panel__error-banner--warning" : ""}`} role="alert">
          <strong>{t(degradedWarning ? "remote.status.degraded" : "remote.status.failed")}</strong>
          <span>{t(remoteConnectionErrorSummaryKey(status), { host: host?.label || hostId })}</span>
        </div>
      )}

      {status?.state === "reconnecting" && (
        <div className="remote-panel__banner" role="status">
          {t("remote.banner.reconnecting", { n: status.attempt ?? 1 })}
        </div>
      )}

      <nav className="remote-panel__tabs" role="tablist">
        {(["files", "ports", "server"] as RemoteExplorerTab[]).map((id) => (
          <button
            key={id}
            role="tab"
            aria-selected={tab === id}
            className={`remote-panel__tab ${tab === id ? "is-active" : ""}`}
            onClick={() => setTab(id)}
          >
            {t(`remote.tab.${id}`)}
          </button>
        ))}
      </nav>

      <div className="remote-panel__body">
        {tab === "files" && <RemoteFilesTab hostId={hostId} connected={connected} />}
        {tab === "ports" && <RemotePortsTab hostId={hostId} connected={connected} />}
        {tab === "server" && <RemoteServerTab hostId={hostId} connected={connected} defaultWorkspace={host?.defaultWorkspace} />}
      </div>
    </section>
  );
}

// ── Files tab: lean lazy tree + preview/edit ──

interface RemoteTreeMenuTarget {
  x: number;
  y: number;
  path: string;
  isDir: boolean;
}

// tl2199 R-c: the tree renders through the tl2121 virtualization infra
// (@tanstack/react-virtual + safe jsdom fallbacks), the same shape
// WorkspacePanel already runs for remote tabs. One flat row list replaces the
// recursive ul/li render so mounted DOM stays O(visible rows) regardless of
// directory size (a 10K-entry dir no longer mounts 10K nodes).
const REMOTE_TREE_ROW_ESTIMATE_PX = 24;
const REMOTE_TREE_OVERSCAN = 10;
const REMOTE_TREE_INITIAL_RECT = { width: 360, height: 480 };
const REMOTE_TREE_OBSERVE_RECT = createSafeObserveElementRect(REMOTE_TREE_INITIAL_RECT);
const REMOTE_TREE_MEASURE_ELEMENT = createSafeMeasureElement(REMOTE_TREE_ROW_ESTIMATE_PX);

type RemoteTreeRow =
  | { kind: "entry"; key: string; path: string; name: string; isDir: boolean; depth: number }
  | { kind: "empty"; key: string; depth: number }
  | { kind: "dirError"; key: string; dir: string; depth: number }
  | { kind: "loading"; key: string; depth: number; loaded: number; total: number }
  // tl2188r5 S1 策略面: a partially-loaded listing offers the user-paced
  // 加载更多 continuation instead of the frontend having pulled the whole
  // 74K-entry dir in one wire burst (the NAS killer shape).
  | { kind: "more"; key: string; dir: string; depth: number; loaded: number };

// tl2199 R-b: how many entries land per progressive paint. Cyberduck drives
// the same delivery-layer shape with sftp.listing.chunksize (default 20); we
// paint larger blocks because rows are virtualized and cheap.
// tl2188r5: the value is now ALSO the wire page size — the backend delivers
// remoteListPageSize-entry pages (aligned, 400) so one page lands as one
// paint block.
const REMOTE_TREE_CHUNK_SIZE = 400;

function buildRemoteTreeRows(
  rootPath: string,
  entriesByDir: Record<string, RemoteDirEntry[]>,
  openDirs: Set<string>,
  dirErrs: Record<string, string>,
  loadingDirs: Record<string, { loaded: number; total: number }>,
  dirHasMore: Record<string, boolean>,
): RemoteTreeRow[] {
  const rows: RemoteTreeRow[] = [];
  const walk = (dir: string, depth: number) => {
    const entries = entriesByDir[dir];
    if (!entries) {
      const loading = loadingDirs[dir];
      if (loading) {
        // Listing in flight, nothing painted yet: pending spinner row.
        rows.push({ kind: "loading", key: `loading:${dir}`, depth, loaded: loading.loaded, total: loading.total });
      } else if (depth > 0 && dirErrs[dir]) {
        // Root load failures render the top-level error block; only nested
        // expansions carry the inline error row (tl2167 failure memory).
        rows.push({ kind: "dirError", key: `error:${dir}`, dir, depth });
      }
      return;
    }
    if (entries.length === 0) {
      rows.push({ kind: "empty", key: `empty:${dir}`, depth });
      return;
    }
    for (const entry of entries) {
      rows.push({ kind: "entry", key: entry.path, path: entry.path, name: entry.name, isDir: entry.isDir, depth });
      if (entry.isDir && openDirs.has(entry.path)) walk(entry.path, depth + 1);
    }
    // tl2188r5 S1: the listing has more pages server-side — offer the
    // continuation row after the loaded children.
    if (dirHasMore[dir]) {
      rows.push({ kind: "more", key: `more:${dir}`, dir, depth: depth + 1, loaded: entries.length });
    }
  };
  walk(rootPath, 0);
  return rows;
}

// tl2188r5 S1 策略面 comparator: dirs first, then case-insensitive name —
// applied to the ACCUMULATED prefix on every page (same ordering the
// full-listing path used; pages arrive in server order).
function compareRemoteEntries(a: RemoteDirEntry, b: RemoteDirEntry): number {
  if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
  return a.name.toLowerCase().localeCompare(b.name.toLowerCase());
}

// tl2199: `listDir` is the data seam for the large-directory tests; production
// callers omit it and hit the bridge exactly as before. tl2188r5: `listDirPage`
// is the paged seam — the component fetches caller-paced pages through it;
// `listDir` (when provided by legacy tests) wraps as a single done page.
export function RemoteFilesTab({
  hostId,
  connected,
  initialRoot = ".",
  listDir,
  listDirPage,
  closeDirListing,
}: {
  hostId: string;
  connected: boolean;
  initialRoot?: string;
  listDir?: (hostId: string, path: string) => Promise<RemoteDirEntry[]>;
  listDirPage?: (hostId: string, path: string) => Promise<RemoteDirPageView>;
  closeDirListing?: (hostId: string, path: string) => void;
}) {
  const t = useT();
  const { showToast } = useToast();
  const [entriesByDir, setEntriesByDir] = useState<Record<string, RemoteDirEntry[]>>({});
  const [openDirs, setOpenDirs] = useState<Set<string>>(new Set());
  const [selected, setSelected] = useState<string | null>(null);
  const [loadErr, setLoadErr] = useState("");
  // tl2167: per-directory failure memory — a failed expansion must render an
  // inline, retryable error instead of collapsing into a silent empty list.
  const [dirErrs, setDirErrs] = useState<Record<string, string>>({});
  // tl2199 R-b: progressive-paint bookkeeping (loaded/total per listing).
  const [loadingDirs, setLoadingDirs] = useState<Record<string, { loaded: number; total: number }>>({});
  // tl2188r5 S1 策略面: per-dir has-more flag — the listing has further pages
  // server-side (page fetch landed with done=false). Drives the 加载更多 row.
  const [dirHasMore, setDirHasMore] = useState<Record<string, boolean>>({});
  const [treeMenu, setTreeMenu] = useState<RemoteTreeMenuTarget | null>(null);
  const [fileInfoPoint, setFileInfoPoint] = useState<{ x: number; y: number } | null>(null);
  const [fileInfo, setFileInfo] = useState<RemoteFileInfoView | null>(null);
  const [fileInfoErr, setFileInfoErr] = useState("");
  const rootPath = initialRoot.trim() || "."; // remote workspace or home; RealPath resolves it server-side
  const treeRef = useRef<HTMLDivElement | null>(null);
  // tl2199 R-b: per-directory sequence guard — chunk writes from a stale
  // loadDir (retry / re-expand / reconnect refresh racing an older call) are
  // dropped instead of interleaving (fast-path reconciliation discipline).
  const loadSeqRef = useRef<Record<string, number>>({});
  const clearLoading = useCallback((path: string) => {
    setLoadingDirs((m) => {
      if (!(path in m)) return m;
      const next = { ...m };
      delete next[path];
      return next;
    });
  }, []);

  // fetchPage is the single wire seam (tl2188r5 S1 策略面): paged backend
  // when available, legacy full-listing test seam wrapped as one done page.
  const fetchPage = useCallback(
    (path: string): Promise<RemoteDirPageView> => {
      if (listDirPage) return listDirPage(hostId, path);
      if (listDir) return listDir(hostId, path).then((entries) => ({ entries, done: true }));
      return app.ListRemoteDirPage(hostId, path);
    },
    [hostId, listDir, listDirPage],
  );

  const loadDir = useCallback(
    async (path: string) => {
      const seq = (loadSeqRef.current[path] ?? 0) + 1;
      loadSeqRef.current[path] = seq;
      const isCurrent = () => loadSeqRef.current[path] === seq;
      // tl2188r4 C3: save the old entries before re-listing. On error OR
      // interruption (isCurrent false), restore them so the tree keeps
      // showing the last known state instead of a partial new listing
      // (production: reconnect → refreshAll → loadDir fails mid-stream →
      // 74K tree collapses to 400 entries).
      const oldEntries = entriesByDir[path];
      const restoreOld = () => {
        if (oldEntries) setEntriesByDir((m) => ({ ...m, [path]: oldEntries }));
      };
      setLoadingDirs((m) => ({ ...m, [path]: { loaded: 0, total: 0 } }));
      try {
        // tl2188r5 S1: ONE wire page (400 entries, caller-paced) instead of
        // the unbounded full listing the NAS punishes with a session kill.
        // The first page lands as one paint block (page size = chunk size);
        // deeper pages ride the user-paced 加载更多 row.
        const page = await fetchPage(path);
        if (!isCurrent()) { restoreOld(); return; }
        const entries = [...page.entries].sort(compareRemoteEntries);
        const total = entries.length;
        for (let end = Math.min(REMOTE_TREE_CHUNK_SIZE, total); ; end = Math.min(end + REMOTE_TREE_CHUNK_SIZE, total)) {
          if (!isCurrent()) { restoreOld(); return; }
          const prefix = entries.slice(0, end);
          setEntriesByDir((m) => ({ ...m, [path]: prefix }));
          setLoadingDirs((m) => ({ ...m, [path]: { loaded: end, total } }));
          if (end >= total) break;
          // Yield a frame between blocks so the painted prefix actually
          // reaches the screen before the next block commits.
          await new Promise((resolve) => setTimeout(resolve, 0));
        }
        if (!isCurrent()) { restoreOld(); return; }
        clearLoading(path);
        setDirHasMore((m) => ({ ...m, [path]: !page.done }));
        setDirErrs((m) => {
          if (!m[path]) return m;
          const next = { ...m };
          delete next[path];
          return next;
        });
        setLoadErr("");
      } catch (e) {
        if (!isCurrent()) { restoreOld(); return; }
        clearLoading(path);
        // tl2188r4 C3: restore the old entries on error — the tree keeps the
        // last known state instead of a partial new listing.
        restoreOld();
        // tl2188r6: a directory the server refuses to list is a state, not a
        // wire error — plain language (plus what is still on screen) instead
        // of the raw "connection lost: read header: EOF".
        const kept = oldEntries?.length ?? 0;
        const msg = isRemoteDirUnavailable(e)
          ? kept > 0
            ? t("remote.tree.dirUnavailableMore", { n: kept })
            : t("remote.tree.dirUnavailable")
          : t("remote.tree.loadError", { err: String(e) });
        setLoadErr(msg);
        setDirErrs((m) => ({ ...m, [path]: String(e) }));
      }
    },
    [clearLoading, entriesByDir, fetchPage, hostId, t],
  );

  // loadMore fetches the NEXT page for a partially-loaded dir (tl2188r5 S1):
  // appends to the accumulated entries, re-sorts, and updates the has-more
  // flag. Same seq guard as loadDir — a stale continuation (retry racing a
  // re-list) is dropped instead of interleaving.
  const loadMore = useCallback(
    async (path: string) => {
      const seq = (loadSeqRef.current[path] ?? 0) + 1;
      loadSeqRef.current[path] = seq;
      const isCurrent = () => loadSeqRef.current[path] === seq;
      const current = entriesByDir[path] ?? [];
      setLoadingDirs((m) => ({ ...m, [path]: { loaded: current.length, total: 0 } }));
      try {
        const page = await fetchPage(path);
        if (!isCurrent()) return;
        // De-dup on append: a page fetch racing a refresh could double-deliver
        // an entry (fast-path reconciliation discipline — never trust the
        // wire to be replay-free).
        const seen = new Set(current.map((e) => e.path));
        const fresh = page.entries.filter((e) => !seen.has(e.path));
        const merged = [...current, ...fresh].sort(compareRemoteEntries);
        setEntriesByDir((m) => ({ ...m, [path]: merged }));
        clearLoading(path);
        if (page.done) {
          setDirHasMore((m) => {
            if (!(path in m)) return m;
            const next = { ...m };
            delete next[path];
            return next;
          });
          setDirErrs((m) => {
            if (!m[path]) return m;
            const next = { ...m };
            delete next[path];
            return next;
          });
          setLoadErr("");
        } else {
          setDirHasMore((m) => ({ ...m, [path]: true }));
        }
      } catch (e) {
        if (!isCurrent()) return;
        clearLoading(path);
        // Continuation failure keeps the loaded prefix on screen (r4 C3
        // semantics) and surfaces the retryable error row.
        // tl2188r6: server-refused directory → plain-language state carrying
        // the "N loaded / rest unavailable / retry" facts.
        const msg = isRemoteDirUnavailable(e)
          ? current.length > 0
            ? t("remote.tree.dirUnavailableMore", { n: current.length })
            : t("remote.tree.dirUnavailable")
          : t("remote.tree.loadError", { err: String(e) });
        setLoadErr(msg);
        setDirErrs((m) => ({ ...m, [path]: String(e) }));
      }
    },
    [clearLoading, entriesByDir, fetchPage, hostId, t],
  );

  // tl2199 R-d: cache refresh exit (the FileZilla is_outdated minimal shape).
  // The per-directory session cache survives navigation (that is the point),
  // but a reconnect invalidates everything the old connection knew — so any
  // disconnect→connect transition (including the first mount on an already
  // connected host, prev=null) re-lists the root and every expanded dir, and
  // the toolbar refresh button does the same on demand.
  // tl2188r4 C3: do NOT clear dirErrs here — loadDir's success path clears
  // per-dir errors. Clearing upfront hides errors while the re-list is in
  // flight and loses the error state if the re-list fails.
  const refreshAll = useCallback(() => {
    if (!connected) return;
    void loadDir(rootPath);
    openDirs.forEach((dir) => void loadDir(dir));
  }, [connected, loadDir, openDirs, rootPath]);
  const prevConnectedRef = useRef<boolean | null>(null);
  useEffect(() => {
    const prev = prevConnectedRef.current;
    prevConnectedRef.current = connected;
    if (prev === connected || !connected) return;
    refreshAll();
  }, [connected, refreshAll]);

  // Close the tree menu on any outside click (portal menus have no owner).
  useEffect(() => {
    if (!treeMenu && !fileInfo) return;
    const close = () => {
      setTreeMenu(null);
      setFileInfo(null);
      setFileInfoErr("");
      setFileInfoPoint(null);
    };
    window.addEventListener("click", close, { once: true });
    return () => window.removeEventListener("click", close);
  }, [treeMenu, fileInfo]);

  const toggleDir = (path: string) => {
    setOpenDirs((prev) => {
      const next = new Set(prev);
      if (next.has(path)) {
        next.delete(path);
        // tl2188r5 S1: collapsing releases the server-side dir handle early
        // (paged listings hold one SFTP subsystem session per dir) instead of
        // waiting for reconnect/GC. Fire-and-forget — collapse must never
        // block on the wire.
        try {
          (closeDirListing ?? ((hid: string, p: string) => app.CloseRemoteDirListing(hid, p)))(hostId, path);
        } catch {
          // mock environments without the binding: nothing to release
        }
        setDirHasMore((m) => {
          if (!(path in m)) return m;
          const nm = { ...m };
          delete nm[path];
          return nm;
        });
      } else {
        next.add(path);
        if (!entriesByDir[path]) void loadDir(path);
      }
      return next;
    });
  };

  const openTreeMenu = (event: ReactMouseEvent, path: string, isDir: boolean) => {
    event.preventDefault();
    event.stopPropagation();
    setFileInfo(null);
    setFileInfoPoint(null);
    setTreeMenu({ x: event.clientX, y: event.clientY, path, isDir });
  };

  const showProperties = (path: string, at: { x: number; y: number }) => {
    setTreeMenu(null);
    setFileInfo(null);
    setFileInfoErr("");
    setFileInfoPoint(at);
    app.RemoteFileInfo(hostId, path)
      .then((info) => setFileInfo(info))
      .catch((e) => setFileInfoErr(formatActionError("remote.tree.properties", e)));
  };

  const downloadEntry = (path: string) => {
    setTreeMenu(null);
    app
      .DownloadRemoteFile(hostId, path)
      .then((localPath) => showToast(t("remote.tree.downloadSaved", { path: localPath }), "info"))
      .catch((e) => showToast(formatActionError("remote.tree.downloadFailed", e), "error"));
  };

  // tl2199 R-c: flat row model for the virtualized tree. Expanded dirs splice
  // their children inline; failures keep the tl2167 inline retry row; R-b
  // chunked listings append a progress row while blocks are still landing;
  // tl2188r5 partial listings append the 加载更多 continuation row.
  const treeRows = useMemo(
    () => buildRemoteTreeRows(rootPath, entriesByDir, openDirs, dirErrs, loadingDirs, dirHasMore),
    [rootPath, entriesByDir, openDirs, dirErrs, loadingDirs, dirHasMore],
  );
  // tl2199 R-b: aggregate paint progress for the sticky top status strip.
  // Per-directory progress rows inside the virtualized row model would sit at
  // the end of a 10K+ listing — outside the rendered window forever — so the
  // user-visible counter lives above the viewport instead.
  const paintProgress = useMemo(() => {
    const dirs = Object.values(loadingDirs);
    if (dirs.length === 0) return null;
    return {
      loaded: dirs.reduce((acc, d) => acc + d.loaded, 0),
      total: dirs.reduce((acc, d) => acc + d.total, 0),
      pending: dirs.some((d) => d.total === 0),
    };
  }, [loadingDirs]);
  const getTreeRowKey = useCallback((index: number) => treeRows[index]?.key ?? index, [treeRows]);
  const rowVirtualizer = useVirtualizer({
    count: treeRows.length,
    getScrollElement: () => treeRef.current,
    estimateSize: () => REMOTE_TREE_ROW_ESTIMATE_PX,
    getItemKey: getTreeRowKey,
    overscan: REMOTE_TREE_OVERSCAN,
    initialRect: REMOTE_TREE_INITIAL_RECT,
    observeElementRect: REMOTE_TREE_OBSERVE_RECT,
    measureElement: REMOTE_TREE_MEASURE_ELEMENT,
    // tl2199 R2: required for containerRef (viewport height) and direct
    // measureElement/ResizeObserver row transform updates without React #185.
    // Matches WorkspacePanel/LineNumberCode/HljsDiff/VirtualMenu.
    directDomUpdates: true,
  });
  const virtualTreeItems = rowVirtualizer.getVirtualItems();

  const renderTreeRow = (row: RemoteTreeRow) => {
    // The old recursive tree indented via the <li> wrapper; rows are now
    // absolutely positioned, so the depth indent lands on the row itself
    // (+4px keeps the button's own horizontal padding from the old rule).
    const indent = { paddingLeft: 4 + row.depth * 12 };
    if (row.kind === "entry") {
      if (row.isDir) {
        return (
          <button
            className="remote-tree__row"
            style={indent}
            onClick={() => toggleDir(row.path)}
            onContextMenu={(event) => openTreeMenu(event, row.path, true)}
            role="treeitem"
            aria-expanded={openDirs.has(row.path)}
            /* tl2187: hover shows the full path (tl1510 pattern); the row
               itself wraps instead of cutting the name. */
            title={row.path}
          >
            {openDirs.has(row.path) ? "▾" : "▸"} {row.name}/
          </button>
        );
      }
      return (
        <button
          className={`remote-tree__row ${selected === row.path ? "is-selected" : ""}`}
          style={indent}
          onClick={() => setSelected(row.path)}
          onContextMenu={(event) => openTreeMenu(event, row.path, false)}
          role="treeitem"
          /* tl2187: hover shows the full path (tl1510 pattern); the row
             itself wraps instead of cutting the name. */
          title={row.path}
        >
          {row.name}
        </button>
      );
    }
    if (row.kind === "empty") {
      return (
        <div className="remote-tree__empty" style={indent}>
          {t("remote.tree.empty")}
        </div>
      );
    }
    if (row.kind === "loading") {
      // tl2199 R-b: pending (nothing painted) or mid-chunk progress.
      return (
        <div className="remote-tree__loading" style={indent} role="status">
          {row.total > 0 && row.loaded > 0
            ? t("remote.tree.loadingProgress", { n: `${row.loaded}/${row.total}` })
            : t("remote.tree.loading")}
        </div>
      );
    }
    if (row.kind === "more") {
      // tl2188r5 S1 策略面: the user-paced continuation — clicking pulls the
      // next 400-entry page (a 1-4 request wire burst), keeping the sustained
      // READDIR burst that kills the NAS session out of the wire.
      const busy = !!loadingDirs[row.dir];
      return (
        <button
          className="remote-tree__row remote-tree__more"
          style={indent}
          onClick={() => void loadMore(row.dir)}
          disabled={busy}
        >
          {busy ? t("remote.tree.loading") : t("remote.tree.loadMore", { n: row.loaded })}
        </button>
      );
    }
    return (
      <div className="remote-tree__error-row" style={indent}>
        <span className="remote-panel__error" role="alert">
          {/* tl2188r6: a server-refused directory reads as a state (what is
              still loaded / retry) — never as a connection error. */}
          {isRemoteDirUnavailable(dirErrs[row.dir])
            ? (entriesByDir[row.dir]?.length ?? 0) > 0
              ? t("remote.tree.dirUnavailableMore", { n: entriesByDir[row.dir]?.length ?? 0 })
              : t("remote.tree.dirUnavailable")
            : t("remote.tree.loadError", { err: dirErrs[row.dir] })}
        </span>
        <button className="btn btn--secondary btn--small" onClick={() => void loadDir(row.dir)}>
          {t("remote.tree.retry")}
        </button>
      </div>
    );
  };

  if (!connected) return <p className="remote-panel__hint">{t("remote.status.stopped")}</p>;

  const menuItems: FloatingMenuItem[] = treeMenu
    ? [
        ...(treeMenu.isDir
          ? []
          : [
              {
                icon: <Download size={14} />,
                label: t("remote.tree.downloadToLocal"),
                onSelect: () => downloadEntry(treeMenu.path),
              },
            ]),
        {
          icon: <FileQuestion size={14} />,
          label: t("remote.tree.properties"),
          onSelect: () => showProperties(treeMenu.path, { x: treeMenu.x, y: treeMenu.y }),
        },
      ]
    : [];

  return (
    <div className={`remote-files${selected ? " remote-files--preview-open" : ""}`}>
      <div className="remote-files__toolbar">
        <button
          className="btn btn--ghost btn--small"
          onClick={refreshAll}
          disabled={!connected}
          title={t("remote.tree.refresh")}
        >
          <RefreshCw size={13} /> {t("remote.tree.refresh")}
        </button>
      </div>
      <div className="remote-files__tree" role="tree" ref={treeRef}>
        {loadErr && (
          <div className="remote-tree__load-error" role="alert">
            <p className="remote-panel__error">{loadErr}</p>
            <div className="remote-tree__load-error-actions">
              <button className="btn btn--secondary btn--small" onClick={() => void loadDir(rootPath)}>
                {t("remote.tree.retry")}
              </button>
              <span className="remote-panel__hint">{t("remote.tree.retryHint")}</span>
            </div>
          </div>
        )}
        {paintProgress && (
          <div className="remote-tree__loading remote-tree__loading--top" role="status">
            {paintProgress.pending || paintProgress.total === 0
              ? t("remote.tree.loading")
              : t("remote.tree.loadingProgress", { n: `${paintProgress.loaded}/${paintProgress.total}` })}
          </div>
        )}
        {treeRows.length > 0 && (
          <div
            className="remote-tree__viewport"
            data-virtualized="true"
            data-virtual-total={treeRows.length}
            ref={rowVirtualizer.containerRef}
            style={{ position: "relative", width: "100%", height: `${rowVirtualizer.getTotalSize()}px` }}
          >
            {virtualTreeItems.map((vItem) => {
              const row = treeRows[vItem.index];
              if (!row) return null;
              return (
                <div
                  key={row.key}
                  data-index={vItem.index}
                  ref={rowVirtualizer.measureElement}
                  style={{
                    position: "absolute",
                    top: 0,
                    left: 0,
                    width: "100%",
                    // tl2199 R2: render initial Y offset alongside directDomUpdates
                    // (LineNumberCode pattern) so rows never stack at y=0 before
                    // containerRef / elementsCache populate on first mount.
                    transform: `translate3d(0, ${vItem.start}px, 0)`,
                  }}
                >
                  {renderTreeRow(row)}
                </div>
              );
            })}
          </div>
        )}
      </div>
      {/* tl2187: the preview pane only renders while a file is selected — an
          empty flex:1 pane used to hold blank space below the height-capped
          tree while the tree clipped rows at its own fold. */}
      {selected ? (
        <div className="remote-files__view">
          <RemoteFileView hostId={hostId} path={selected} connected={connected} />
        </div>
      ) : null}
      {treeMenu && (
        <FloatingMenu x={treeMenu.x} y={treeMenu.y} estimatedHeight={menuItems.length * 32 + 8} className="workspace-tree-menu">
          <FloatingMenuItems items={menuItems} />
        </FloatingMenu>
      )}
      {(fileInfo || fileInfoErr) && (
        <FloatingMenu x={fileInfoPoint?.x ?? 240} y={fileInfoPoint?.y ?? 120} estimatedHeight={190} className="workspace-tree-menu remote-properties">
          {fileInfoErr ? (
            <p className="remote-panel__error" role="alert">{fileInfoErr}</p>
          ) : fileInfo ? (
            <dl className="remote-properties__grid">
              <dt>{t("remote.properties.name")}</dt>
              <dd>{fileInfo.name}</dd>
              <dt>{t("remote.properties.type")}</dt>
              <dd>{fileInfo.isDir ? t("remote.properties.typeDir") : t("remote.properties.typeFile")}{fileInfo.symlink ? ` (${t("remote.properties.typeSymlink")})` : ""}</dd>
              <dt>{t("remote.properties.size")}</dt>
              <dd>{formatBytes(fileInfo.size)}</dd>
              <dt>{t("remote.properties.permissions")}</dt>
              <dd className="remote-properties__mono">{fileInfo.modeString || "—"}</dd>
              <dt>{t("remote.properties.modified")}</dt>
              <dd>{formatRemoteMtime(fileInfo.mtimeUnix)}</dd>
            </dl>
          ) : null}
        </FloatingMenu>
      )}
    </div>
  );
}


function formatRemoteMtime(mtimeUnix: number): string {
  if (!mtimeUnix) return "—";
  try {
    return new Date(mtimeUnix * 1000).toLocaleString();
  } catch {
    return String(mtimeUnix);
  }
}

function RemoteFileView({ hostId, path, connected }: { hostId: string; path: string; connected: boolean }) {
  const t = useT();
  const { showToast } = useToast();
  const [preview, setPreview] = useState<RemoteFilePreview | null>(null);
  const [body, setBody] = useState("");
  const [draft, setDraft] = useState<string | null>(null);
  const [mtime, setMtime] = useState(0);
  const [binary, setBinary] = useState(false);
  const [truncated, setTruncated] = useState(false);
  const [saving, setSaving] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [err, setErr] = useState("");

  const load = useCallback(async () => {
    const p = await app.ReadRemoteFile(hostId, path);
    setPreview(p);
    setBody(p.body);
    setDraft(null);
    setMtime(p.mtimeUnix);
    setBinary(p.binary);
    setTruncated(p.truncated);
    setErr(p.err ?? "");
  }, [hostId, path]);

  useEffect(() => {
    void load();
  }, [load]);

  const editable = connected && !binary && !truncated && !err && !preview?.kind;
  const dirty = draft !== null && draft !== body;

  const save = async (force: boolean) => {
    if (draft === null) return;
    setSaving(true);
    try {
      const res = await app.WriteRemoteFile(hostId, path, draft, force ? 0 : mtime);
      if (res.conflict) {
        setConflict(true);
        return;
      }
      setBody(draft);
      setDraft(null);
      setMtime(res.newMtimeUnix);
      setConflict(false);
    } finally {
      setSaving(false);
    }
  };

  // tl2167: media previews render from the short-lived media proxy URL; the
  // bytes never touch the editor pipeline. An over-cap image steers to the
  // download path instead of a dead end.
  if (preview?.kind === "image") {
    return (
      <div className="remote-file-view">
        <div className="remote-file-view__toolbar">
          <span className="remote-file-view__path">{path}</span>
          {preview.mediaTooLarge && (
            <button
              className="btn btn--secondary"
              onClick={() =>
                void app
                  .DownloadRemoteFile(hostId, path)
                  .then((localPath) => showToast(t("remote.tree.downloadSaved", { path: localPath }), "info"))
                  .catch((e) => showToast(formatActionError("remote.tree.downloadFailed", e), "error"))
              }
            >
              {t("remote.image.downloadToView")}
            </button>
          )}
        </div>
        {preview.mediaTooLarge || !preview.url ? (
          <p className="remote-panel__hint">{t("remote.image.tooLarge")}</p>
        ) : (
          <div className="remote-file-view__media">
            <img src={preview.url} alt={path} decoding="async" draggable={false} />
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="remote-file-view">
      <div className="remote-file-view__toolbar">
        <span className="remote-file-view__path">{path}</span>
        {err && <span className="remote-panel__error">{err}</span>}
        {binary && <span className="remote-panel__hint">{t("remote.editor.binaryBlocked")}</span>}
        {truncated && <span className="remote-panel__hint">{t("remote.editor.truncatedBlocked")}</span>}
        {editable && draft === null && (
          <button className="btn btn--secondary" onClick={() => setDraft(body)}>{t("remote.editor.edit")}</button>
        )}
        {draft !== null && (
          <button className="btn btn--primary" disabled={saving || !dirty || !connected} onClick={() => void save(false)}>
            {saving ? t("remote.editor.saving") : t("remote.editor.save")}
          </button>
        )}
        {draft !== null && !connected && <span className="remote-panel__hint">{t("remote.editor.readOnlyDisconnected")}</span>}
      </div>
      {draft === null ? (
        <CodeViewer value={body} readOnly />
      ) : (
        <textarea
          className="remote-file-view__editor"
          value={draft}
          spellCheck={false}
          onChange={(e) => setDraft(e.target.value)}
        />
      )}
      {conflict && (
        <div className="remote-file-view__conflict" role="alertdialog">
          <p><strong>{t("remote.editor.conflictTitle")}</strong></p>
          <p>{t("remote.editor.conflictBody")}</p>
          <button className="btn btn--secondary" onClick={() => void load()}>{t("remote.editor.reload")}</button>
          <button className="btn btn--danger" onClick={() => void save(true)}>{t("remote.editor.overwrite")}</button>
        </div>
      )}
    </div>
  );
}

// ── Ports tab ──

function RemotePortsTab({ hostId, connected }: { hostId: string; connected: boolean }) {
  const t = useT();
  const forwards = useRemoteStore((s) => s.forwards[hostId] ?? EMPTY_REMOTE_FORWARDS);
  const setForwards = useRemoteStore((s) => s.setForwards);
  const [localPort, setLocalPort] = useState(8080);
  const [remoteHost, setRemoteHost] = useState("127.0.0.1");
  const [remotePort, setRemotePort] = useState(80);
  const [label, setLabel] = useState("");
  const [actionErr, setActionErr] = useState("");

  useEffect(() => {
    if (connected) void app.RemoteForwards(hostId).then((f) => setForwards(hostId, f));
  }, [hostId, connected, setForwards]);

  const add = async () => {
    try {
      await app.AddRemoteForward(hostId, { localPort, remoteHost, remotePort, label });
      setLabel("");
      setActionErr("");
    } catch (e) {
      setActionErr(String(e));
    }
  };

  const remove = async (forwardId: string) => {
    try {
      await app.RemoveRemoteForward(hostId, forwardId);
      setActionErr("");
    } catch (e) {
      setActionErr(String(e));
    }
  };

  return (
    <div className="remote-ports">
      {actionErr && <p className="remote-panel__error" role="alert">{actionErr}</p>}
      {forwards.length === 0 ? (
        <p className="remote-panel__hint">{t("remote.ports.empty")}</p>
      ) : (
        <ul className="remote-ports__list">
          {forwards.map((f: RemoteForwardView) => (
            <li key={f.id} className="remote-ports__row">
              <span className={`remote-dot remote-dot--${f.state}`} aria-hidden />
              <span>{f.label || f.id}</span>
              {f.error && <span className="remote-panel__error">{f.error}</span>}
              <button className="btn btn--secondary" onClick={() => void remove(f.id)}>
                {t("remote.ports.remove")}
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="remote-ports__form">
        <input type="number" min={1} max={65535} aria-label={t("remote.ports.localPort")} value={localPort} onChange={(e) => setLocalPort(Number(e.target.value) || 0)} />
        <input aria-label={t("remote.ports.remoteHost")} value={remoteHost} onChange={(e) => setRemoteHost(e.target.value)} />
        <input type="number" min={1} max={65535} aria-label={t("remote.ports.remotePort")} value={remotePort} onChange={(e) => setRemotePort(Number(e.target.value) || 0)} />
        <input aria-label={t("remote.ports.label")} placeholder={t("remote.ports.label")} value={label} onChange={(e) => setLabel(e.target.value)} />
        <button className="btn btn--primary" disabled={!connected || !remoteHost.trim() || localPort < 1 || localPort > 65535 || remotePort < 1 || remotePort > 65535} onClick={() => void add()}>{t("remote.ports.add")}</button>
      </div>
    </div>
  );
}

// ── Server tab ──

function RemoteServerTab({ hostId, connected, defaultWorkspace }: { hostId: string; connected: boolean; defaultWorkspace?: string }) {
  const t = useT();
  const hostServers = useRemoteStore((s) => s.servers[hostId]);
  const setServer = useRemoteStore((s) => s.setServer);
  const [workspace, setWorkspace] = useState("");
  const [logs, setLogs] = useState("");
  const [actionErr, setActionErr] = useState("");
  const logsOpen = useRef(false);
  const workspaceEdited = useRef(false);

  useEffect(() => {
    let cancelled = false;
    workspaceEdited.current = false;
    setWorkspace(resolveRemoteWorkspace(undefined, defaultWorkspace));
    void app.RemoteLastWorkspace(hostId)
      .then((lastWorkspace) => {
        if (!cancelled && !workspaceEdited.current) {
          setWorkspace(resolveRemoteWorkspace(lastWorkspace, defaultWorkspace));
        }
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [defaultWorkspace, hostId]);

  // The panel manages one workspace at a time: the input value, or the host's
  // first registered serve while the input is still empty.
  const statusWorkspace = workspace || Object.keys(hostServers ?? {})[0] || "";
  const server = statusWorkspace ? hostServers?.[statusWorkspace] : undefined;

  useEffect(() => {
    if (!statusWorkspace) return;
    let cancelled = false;
    void app.RemoteServerStatus(hostId, statusWorkspace)
      .then((s) => {
        if (!cancelled) setServer(s);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [hostId, statusWorkspace, setServer]);

  const refreshLogs = async () => {
    if (!statusWorkspace) return;
    logsOpen.current = true;
    try {
      setLogs(await app.RemoteServerLogs(hostId, statusWorkspace, 200));
      setActionErr("");
    } catch (e) {
      setLogs("");
      setActionErr(String(e));
    }
  };

  const start = async () => {
    try {
      setActionErr("");
      await publishNavigationIntent("remote-workspace");
      await app.OpenRemoteWorkspace(hostId, workspace);
    } catch (e) {
      setActionErr(String(e));
    }
  };

  const stop = async () => {
    if (!statusWorkspace) return;
    try {
      setActionErr("");
      await app.StopRemoteServer(hostId, statusWorkspace);
    } catch (e) {
      setActionErr(String(e));
    }
  };

  const state = server?.state ?? "stopped";
  const busy = ["starting", "detect", "install", "waiting_lock", "launch", "health_check", "reuse"].includes(state);
  const stateLabel = state === "ready"
    ? t("remote.server.state.ready")
    : state === "error"
      ? t("remote.server.state.error")
      : busy
        ? t("remote.server.state.starting")
        : t("remote.server.state.stopped");
  const canManageServer = connected && Boolean(server?.workspace) && state !== "stopped";
  return (
    <div className="remote-server">
      <label className="remote-server__ws">
        {t("remote.server.workspace")}
        <input
          value={workspace}
          onChange={(e) => {
            workspaceEdited.current = true;
            setWorkspace(e.target.value);
          }}
          placeholder="~"
        />
      </label>
      <div className="remote-server__status">
        {stateLabel}
        {server?.message ? ` — ${server.message}` : ""}
        {server?.error ? ` — ${server.error}` : ""}
        {actionErr ? ` — ${actionErr}` : ""}
      </div>
      <div className="remote-server__actions">
        <button className="btn btn--primary" disabled={!connected || !workspace || busy} onClick={() => void start()}>
          {t("remote.server.openWeb")}
        </button>
        <button className="btn btn--secondary" disabled={!canManageServer || busy} onClick={() => void stop()}>
          {t("remote.server.stop")}
        </button>
        <button className="btn btn--secondary" disabled={!canManageServer} onClick={() => void refreshLogs()}>
          {t("remote.server.logs")}
        </button>
      </div>
      <p className="remote-panel__hint">{t("remote.server.providerHint")}</p>
      {logsOpen.current && (
        <pre className="remote-server__logs">
          {logs}
          <button className="btn btn--secondary" onClick={() => void refreshLogs()}>{t("remote.server.refreshLogs")}</button>
        </pre>
      )}
    </div>
  );
}

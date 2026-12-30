import { useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent, MouseEvent as ReactMouseEvent, ReactNode } from "react";
import { Copy, ExternalLink, File, Folder, FolderOpen, Hash, Mail, Save } from "lucide-react";
import { app, openExternal } from "../lib/bridge";
import { writeClipboardText } from "../lib/clipboard";
import { t } from "../lib/i18n";
import { classifyLocalLinkTarget, localPathFromHref } from "../lib/localFileUrl";
import { isRemoteLocalPath, useLocalLinkProbe, type LocalLinkTargetStatus } from "../lib/localLinkProbe";
import { localPathHref, relativePathFromHref } from "../lib/localPathLinks";
import type { ExternalOpenerView } from "../lib/types";
import { useToast } from "../lib/toast";
import { MarkdownImageTabContext } from "./MarkdownImageContext";
import { ContextMenu, contextMenuPointFromEvent, type ContextMenuItem, type ContextMenuPoint } from "./ContextMenu";
import { GitHubRepositoryPreview } from "./GitHubRepositoryPreview";

export { localPathFromHref } from "../lib/localFileUrl";

export interface GitHubLinkInfo {
  kind: "issue" | "pull" | "commit";
  owner: string;
  repo: string;
  value: string;
  compactLabel: string;
}

export type LinkIconKind = "github" | "external" | "mail";

function linkText(children: ReactNode): string {
  if (typeof children === "string") return children;
  if (typeof children === "number") return String(children);
  if (!Array.isArray(children)) return "";
  return children
    .map((child) => typeof child === "string" || typeof child === "number" ? String(child) : "")
    .join("");
}

function githubAccessibleLabel(info: GitHubLinkInfo): string {
  const resource = info.kind === "pull"
    ? `pull request #${info.value}`
    : info.kind === "issue"
      ? `issue #${info.value}`
      : `commit ${info.compactLabel}`;
  return `GitHub ${info.owner}/${info.repo} ${resource}`;
}

export function classifyLinkIcon(href?: string): LinkIconKind | null {
  if (!href) return null;
  let url: URL;
  try {
    url = new URL(href);
  } catch {
    return null;
  }

  if (url.protocol === "mailto:") return "mail";
  if (url.protocol !== "https:" && url.protocol !== "http:") return null;
  if (url.protocol === "https:" && ["github.com", "www.github.com"].includes(url.hostname.toLowerCase())) {
    return "github";
  }
  return "external";
}

export function parseGitHubLink(href?: string): GitHubLinkInfo | null {
  if (!href) return null;
  let url: URL;
  try {
    url = new URL(href);
  } catch {
    return null;
  }
  if (url.protocol !== "https:" || !["github.com", "www.github.com"].includes(url.hostname.toLowerCase())) {
    return null;
  }

  const parts = url.pathname.split("/").filter(Boolean);
  if (parts.length !== 4) return null;
  const [owner, repo, resource, value] = parts;
  if (!owner || !repo || !value) return null;

  if (resource === "issues" && /^\d+$/.test(value)) {
    return { kind: "issue", owner, repo, value, compactLabel: `#${value}` };
  }
  if (resource === "pull" && /^\d+$/.test(value)) {
    return { kind: "pull", owner, repo, value, compactLabel: `PR #${value}` };
  }
  if (resource === "commit" && /^[0-9a-f]{7,40}$/i.test(value)) {
    return { kind: "commit", owner, repo, value, compactLabel: value.slice(0, 7) };
  }
  return null;
}

function LinkMark({ kind }: { kind: LinkIconKind }) {
  if (kind === "github") {
    return (
      <svg aria-hidden="true" fill="none" height="13" viewBox="0 0 24 24" width="13">
        <path
          d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3.3-.4 6.8-1.6 6.8-7A5.4 5.4 0 0 0 19.4 4 5 5 0 0 0 19.3.5S18.2.1 15 1.8a13.4 13.4 0 0 0-7 0C4.8.1 3.7.5 3.7.5A5 5 0 0 0 3.6 4a5.4 5.4 0 0 0-1.4 3.7c0 5.4 3.5 6.6 6.8 7A4.8 4.8 0 0 0 8 18v4"
          stroke="currentColor"
          strokeLinecap="round"
          strokeLinejoin="round"
          strokeWidth="2"
        />
        <path
          d="M8 19c-3 .9-3-1.5-4-2"
          stroke="currentColor"
          strokeLinecap="round"
          strokeLinejoin="round"
          strokeWidth="2"
        />
      </svg>
    );
  }
  if (kind === "mail") return <Mail aria-hidden="true" size={13} strokeWidth={2} />;
  return <ExternalLink aria-hidden="true" size={13} strokeWidth={2} />;
}

function openLink(href: string | undefined, showToast?: (text: string, level?: "info" | "error") => void) {
  const local = localPathFromHref(href);
  if (local !== null) {
    // Local paths (linkified plain text or explicit file:/// links) open in
    // the OS default app via the native binding, never in the system browser.
    // Task 1138: a failed open (missing path, denied target) must surface a
    // toast — a silent catch reads as a dead click.
    void app.OpenLocalPath(local).catch((error) => {
      showToast?.(t("localPath.openFailed", { path: local, error: localPathErrorText(error) }), "error");
    });
    return;
  }
  if (href) openExternal(href);
}

function localPathErrorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

// tl2573: true when a non-collapsed selection touches the anchor the event
// fired on. The transcript's own context-menu listener then owns the right
// click (copy / translate / explain on the selected words); the link's file
// menu steps aside so one gesture never means two things. Works off the
// anchor's own document so it needs no global DOM constructor.
function selectionInsideAnchor(event: { currentTarget: EventTarget | null }): boolean {
  const anchor = event.currentTarget;
  if (!anchor || typeof (anchor as Element).ownerDocument !== "object" || (anchor as Element).ownerDocument === null) {
    return false;
  }
  const doc = (anchor as Element).ownerDocument;
  const selection = doc.getSelection();
  if (!selection || selection.isCollapsed || selection.rangeCount === 0) return false;
  const range = selection.getRangeAt(0);
  try {
    return range.intersectsNode(anchor as Node);
  } catch {
    // A Range implementation without intersectsNode: the selection touches
    // the link when its anchor node or focus node lies inside the link.
    return (anchor as Node).contains(range.startContainer) || (anchor as Node).contains(range.endContainer);
  }
}

// Menu actions transform information the link already carries (open, copy,
// derive a compact reference); no network or async work is introduced here.
function richLinkMenuItems(
  href: string,
  github: GitHubLinkInfo | null,
  closeMenu: () => void,
  copyText: (text: string) => void,
): ContextMenuItem[] {
  const isMail = classifyLinkIcon(href) === "mail";
  let copyTarget = href;
  if (isMail) {
    const address = new URL(href).pathname;
    try {
      copyTarget = decodeURIComponent(address);
    } catch {
      // Keep malformed escapes readable without breaking the menu.
      copyTarget = address;
    }
  }
  const reference = github === null
    ? null
    : github.kind === "commit"
      ? `${github.owner}/${github.repo}@${github.compactLabel}`
      : `${github.owner}/${github.repo}#${github.value}`;
  return [
    {
      key: "open",
      icon: <ExternalLink size={13} />,
      label: isMail ? t("richLink.composeEmail") : t("richLink.openInBrowser"),
      onSelect: () => {
        closeMenu();
        openExternal(href);
      },
    },
    { type: "separator", key: "open-separator" },
    {
      key: "copy-link",
      icon: <Copy size={13} />,
      label: isMail ? t("richLink.copyEmail") : t("richLink.copyLink"),
      onSelect: () => copyText(copyTarget),
    },
    ...(reference !== null
      ? [{
          key: "copy-reference",
          icon: <Hash size={13} />,
          label: t("richLink.copyReference"),
          onSelect: () => copyText(reference),
        }]
      : []),
  ];
}

// tl2407: opener discovery used to splice "separator + N items" into the
// MIDDLE of the level-1 chip menu once it resolved, so "Reveal in file
// manager" jumped from row 2 to row 6 while the pointer was travelling toward
// it. The fix decouples the level-1 menu from the discovery result entirely:
// the openers live in a "Open with ▸" submenu (ContextMenu type:"submenu")
// and the level-1 menu is a fixed 6 rows regardless of discovery timing.
//
// Discovery results are shared at module level: every chip in the session
// reads the same snapshot, so sibling chips do not each re-fire the IPC after
// their first right-click. The TTL mirrors the backend catalog cache
// (desktop/internal/desktop/open/opener_core.go ExternalOpenerCatalogTTL =
// 15s). In-flight requests are deliberately NOT deduplicated: a fresh
// right-click always re-asks (cheap for the backend thanks to its own cache),
// which keeps the latest-response race semantics of the pre-tl2407 menu.
type OpenersSnapshot = {
  status: "ready" | "failed";
  openers: ExternalOpenerView[];
  preferred: string;
};
const OPENERS_CACHE_TTL_MS = 15_000;
let openersCache: OpenersSnapshot | null = null;
let openersCacheAt = 0;

async function fetchExternalOpeners(): Promise<OpenersSnapshot> {
  try {
    const next = await app.ExternalOpeners();
    const snap: OpenersSnapshot = {
      status: "ready",
      openers: Array.isArray(next.openers) ? next.openers : [],
      preferred: next.preferred ?? "",
    };
    openersCache = snap;
    openersCacheAt = Date.now();
    return snap;
  } catch {
    // tl2407: a failed discovery degrades to the "none found" placeholder —
    // it must never surface as an unhandled rejection nor collapse the level-1
    // menu. The failure is cached under the same TTL so sibling chips do not
    // re-fail within the window.
    const snap: OpenersSnapshot = { status: "failed", openers: [], preferred: "" };
    openersCache = snap;
    openersCacheAt = Date.now();
    return snap;
  }
}

function cachedOpeners(): OpenersSnapshot | null {
  return openersCache !== null && Date.now() - openersCacheAt < OPENERS_CACHE_TTL_MS
    ? openersCache
    : null;
}

type OpenersView =
  | { status: "pending"; openers: []; preferred: "" }
  | OpenersSnapshot;

const PENDING_OPENERS: OpenersView = { status: "pending", openers: [], preferred: "" };

// tl2573: the visible reason for a link whose target did not resolve. Three
// groups map onto three short labels; "missing" is only ever said when the
// trusted probe said so (a blank or failed probe is "cannot verify yet").
function linkProblemText(status: LocalLinkTargetStatus): string {
  if (status === "missing") return t("richLink.missing");
  if (status === "denied" || status === "outside") return t("richLink.restricted");
  return t("richLink.unverified");
}

function LinkWarning({ status, compact, title }: { status: LocalLinkTargetStatus | "empty"; compact?: boolean; title: string }) {
  const text = status === "empty" ? t("richLink.emptyTarget") : linkProblemText(status);
  return (
    <span
      className="md-rich-link__warning"
      data-transcript-selection-ignore
      role="img"
      aria-label={text}
      title={title}
    >
      {"⚠"}
      {compact ? null : ` ${text}`}
    </span>
  );
}

// tl2573: `[title]()` — an explicitly empty target. No href at all, so nothing
// can open the current page or directory; the title stays readable and the
// empty address is named next to it.
function EmptyTargetMarkdownLink({ children }: { children: ReactNode }) {
  const text = t("richLink.emptyTarget");
  return (
    <span className="md-rich-link md-rich-link--local md-rich-link--invalid" data-link-state="empty" title={text}>
      <File aria-hidden="true" size={13} strokeWidth={2} />
      <span className="md-rich-link__label">{children}</span>
      <LinkWarning status="empty" title={text} />
    </span>
  );
}

function LocalPathMarkdownLink({
  href,
  path,
  auto = false,
  children,
}: {
  href: string;
  path: string;
  /** Set when the link was linkified from bare text rather than written by the model. */
  auto?: boolean;
  children: ReactNode;
}) {
  const { showToast } = useToast();
  const tabId = useContext(MarkdownImageTabContext);
  const anchorRef = useRef<HTMLAnchorElement>(null);
  const { state, verify, refreshIfStale } = useLocalLinkProbe(tabId, { kind: "absolute", path }, anchorRef);
  const [menuPoint, setMenuPoint] = useState<ContextMenuPoint | null>(null);
  const [openers, setOpeners] = useState<OpenersView>(PENDING_OPENERS);

  const view = state.state === "resolved" ? state.view : null;
  const problem: LocalLinkTargetStatus | null = view !== null && view.status !== "exists" ? view.status : null;
  // One target for hover, copy-path, the selection menu (data-local-path)
  // and the actual open: the probe's normalised path when it answered, the
  // classified path otherwise (the backend still decides at open time).
  const targetPath = view?.path || path;
  const reason = problem !== null ? linkProblemText(problem) : "";
  const title = reason ? `${targetPath}\n${reason}` : targetPath;
  // Exists and "may open" are decided separately: an executable target exists
  // (no warning) but is refused by the opener gate.
  const openBlocked = problem !== null || (view !== null && !view.openable);
  const isDirectory = view?.isDir ?? /[\\/]$/.test(path);
  // A file URL keeps its own spelling (authority-form UNC URLs must not be
  // rewritten); a plain drive / UNC path is exposed as the file URL of the
  // same target so the anchor never carries a bare path as its href.
  const hrefValue = localPathFromHref(href) !== null ? href : localPathHref(targetPath);

  const closeMenu = useCallback(() => setMenuPoint(null), []);
  const openerRequestRef = useRef(0);
  const mountedRef = useRef(true);
  const refreshOpeners = useCallback(() => {
    const cached = cachedOpeners();
    if (cached) {
      setOpeners(cached);
      return;
    }
    setOpeners(PENDING_OPENERS);
    const request = ++openerRequestRef.current;
    void fetchExternalOpeners().then((snap) => {
      if (!mountedRef.current || request !== openerRequestRef.current) return;
      setOpeners(snap);
    });
  }, []);

  useEffect(() => {
    // React StrictMode replays mount effects in development. Reset the guard
    // during every setup so the replayed mount can still accept discoveries.
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      openerRequestRef.current += 1;
    };
  }, []);

  // tl2573: an explicit action re-verifies first (through the TTL cache), so
  // a file deleted or recreated after the last probe is handled by the
  // answer, not by a stale warning. Remote shares skip the re-check: a stat
  // there can block on the network, and the backend decides at open time.
  // The open uses the same target path that hover / copy-path expose.
  const activate = useCallback(async () => {
    closeMenu();
    let latest = view;
    if (!latest && !isRemoteLocalPath(path)) latest = await verify();
    if (latest && latest.status !== "exists") {
      showToast(t("localPath.openFailed", { path: latest.path || path, error: linkProblemText(latest.status) }), "error");
      return;
    }
    // The open uses the same target hover / copy-path expose, in the decoded
    // file-URL form the opener binding has always received.
    const openPath = localPathFromHref(localPathHref(targetPath)) ?? targetPath;
    void app.OpenLocalPath(openPath).catch((error) => {
      showToast(t("localPath.openFailed", { path: openPath, error: localPathErrorText(error) }), "error");
    });
  }, [closeMenu, path, showToast, targetPath, verify, view]);

  const openWith = useCallback((opener: ExternalOpenerView) => {
    closeMenu();
    void app.OpenLocalPathInExternalOpener(targetPath, opener.id).catch((error) => {
      showToast(t("externalOpener.failed", { name: opener.name, error: localPathErrorText(error) }), "error");
    });
  }, [closeMenu, showToast, targetPath]);

  // tl2573: "copy file contents" reads only on this explicit click, through
  // the same gated reader as attachment cards. A failed read never reaches the
  // clipboard, and the backend's reason is surfaced instead of a generic text.
  const copyContents = useCallback(async () => {
    closeMenu();
    try {
      const text = await app.ReadLocalTextFile(targetPath);
      const copied = await writeClipboardText(text);
      showToast(copied ? t("richLink.copied") : t("richLink.copyFailed"), copied ? "info" : "error");
    } catch (error) {
      showToast(t("richLink.copyContentFailed", { error: localPathErrorText(error) }), "error");
    }
  }, [closeMenu, showToast, targetPath]);

  const menuItems = useMemo<ContextMenuItem[]>(() => {
    // The submenu body's three states keep the LEVEL-1 row set constant:
    // pending → searching placeholder; failed or empty → none-found
    // placeholder; ready → the non-file-manager openers (backend order).
    // The placeholder rows are disabled leaves, not an empty array — an empty
    // items array would disable the whole submenu row (ContextMenu contract).
    const available = openers.openers.filter((opener) => opener.kind !== "file-manager");
    const openWithItems: ContextMenuItem[] =
      openers.status === "pending"
        ? [{ key: "open-with-searching", label: t("externalOpener.searching"), disabled: true, onSelect: () => {} }]
        : openers.status === "failed" || available.length === 0
          ? [{ key: "open-with-none", label: t("externalOpener.noneFound"), disabled: true, onSelect: () => {} }]
          : available.map((opener) => ({
              key: `open-with-${opener.id}`,
              label: t("externalOpener.openIn", { name: opener.name }),
              onSelect: () => openWith(opener),
            }));
    return [
      {
        key: "open-default",
        icon: <ExternalLink size={13} />,
        label: t("externalOpener.openDefault"),
        disabled: openBlocked,
        onSelect: () => { void activate(); },
      },
      {
        key: "reveal",
        icon: <FolderOpen size={13} />,
        label: t("externalOpener.reveal"),
        disabled: problem !== null,
        onSelect: () => {
          closeMenu();
          void app.RevealPath(targetPath).catch((error) => {
            showToast(t("externalOpener.failed", { name: t("externalOpener.reveal"), error: localPathErrorText(error) }), "error");
          });
        },
      },
      {
        type: "submenu",
        key: "open-with",
        // tl2429 R2：补图标——ContextMenu submenu 本就支持 icon 字段，缺省导致
        // 本项与同级（打开默认/在文件管理器中显示/复制路径/另存为）不对齐；
        // FolderOpen 与标签页右键菜单同名项（TopicbarMoreMenuContent）同款。
        icon: <FolderOpen size={13} />,
        label: t("externalOpener.openWith"),
        disabled: openBlocked,
        items: openWithItems,
      },
      { type: "separator" as const, key: "path-separator" },
      {
        key: "copy-path",
        icon: <Copy size={13} />,
        label: t("projectTree.copyPath"),
        onSelect: () => {
          closeMenu();
          void writeClipboardText(targetPath);
        },
      },
      // A directory has no text contents to copy; everything else is decided
      // by the gated reader and reported accurately on failure.
      ...(isDirectory
        ? []
        : [{
            key: "copy-content" as const,
            icon: <File size={13} />,
            label: t("richLink.copyContent"),
            disabled: openBlocked,
            onSelect: () => { void copyContents(); },
          }]),
      {
        key: "save-as",
        icon: <Save size={13} />,
        label: t("externalOpener.saveAs"),
        disabled: problem !== null,
        onSelect: () => {
          closeMenu();
          void app.SaveLocalPathAs(targetPath).then((savedPath) => {
            if (savedPath) {
              showToast(t("externalOpener.saved", { path: savedPath }), "info");
            }
          }).catch((error) => {
            showToast(t("externalOpener.failed", { name: t("externalOpener.saveAs"), error: localPathErrorText(error) }), "error");
          });
        },
      },
    ];
  }, [activate, closeMenu, copyContents, isDirectory, openBlocked, openWith, openers, problem, showToast, targetPath]);

  // Task 1138: the chip carries a file-type hint — a trailing separator marks
  // a directory ("templates/", "D:\docs\"), anything else renders as a file.
  // tl2573: a probe answer refines the hint (a directory spelled without the
  // trailing separator is still shown as one).
  return (
    <>
      <a
        ref={anchorRef}
        className={`md-rich-link md-rich-link--local${problem !== null ? " md-rich-link--invalid" : ""}`}
        href={hrefValue}
        title={title}
        data-path-kind={isDirectory ? "directory" : "file"}
        data-local-path={problem === null ? targetPath : undefined}
        data-link-state={problem ?? undefined}
        data-link-auto={auto ? "true" : undefined}
        onMouseEnter={refreshIfStale}
        onFocus={refreshIfStale}
        onClick={(event) => {
          event.preventDefault();
          void activate();
        }}
        onAuxClick={(event) => {
          if (event.button !== 1) return;
          event.preventDefault();
          void activate();
        }}
        onMouseDown={(event) => {
          if (event.button === 1) event.preventDefault();
        }}
        onContextMenu={(event) => {
          // tl2573: a non-collapsed selection inside this link keeps the
          // transcript text context menu (copy / translate / explain). The
          // link's own file menu only opens when nothing is selected here.
          if (selectionInsideAnchor(event)) return;
          event.preventDefault();
          event.stopPropagation();
          setMenuPoint(contextMenuPointFromEvent(event));
          refreshOpeners();
        }}
      >
        {isDirectory
          ? <Folder aria-hidden="true" size={13} strokeWidth={2} />
          : <File aria-hidden="true" size={13} strokeWidth={2} />}
        <span className="md-rich-link__label">{children}</span>
        {problem !== null && (
          <LinkWarning status={problem} compact={auto} title={title} />
        )}
      </a>
      <ContextMenu
        open={menuPoint !== null}
        point={menuPoint}
        items={menuItems}
        onClose={closeMenu}
        minWidth={220}
        ariaLabel={t("externalOpener.choose")}
      />
    </>
  );
}

// Task 1158: a workspace-relative path chip ("docs/issues/design/x.md").
// The recognizer (linkifyLocalPaths, kind "rel") only vouches for the SHAPE;
// existence and the anchor are decided by the authoritative backend probe —
// it resolves the token against the session's project root (never the desktop
// process cwd) and stats the target. Before the probe settles the chip renders
// optimistically and a click awaits the in-flight probe instead of doing
// nothing.
// tl2573: the same component now also carries an explicit `[title](docs/x.md)`
// link, and the probe answer is state-bearing. An auto chip keeps its old
// contract (anything but "exists" degrades to plain text — no dead chip, and
// plain path-shaped text never fills the transcript with warnings). An
// explicit link keeps its title and shows WHY the target did not resolve,
// so "file not found" is only said when the probe said so.
function RelativePathMarkdownLink({
  href,
  relPath,
  auto = false,
  children,
}: {
  href: string;
  relPath: string;
  auto?: boolean;
  children: ReactNode;
}) {
  const { showToast } = useToast();
  const tabId = useContext(MarkdownImageTabContext);
  const anchorRef = useRef<HTMLAnchorElement>(null);
  const { state, verify, refreshIfStale } = useLocalLinkProbe(tabId, { kind: "relative", path: relPath }, anchorRef);
  const [menuPoint, setMenuPoint] = useState<ContextMenuPoint | null>(null);
  const closeMenu = useCallback(() => setMenuPoint(null), []);
  const view = state.state === "resolved" ? state.view : null;
  const resolved = view !== null && view.status === "exists" ? view.path : null;
  const problem: LocalLinkTargetStatus | null = view !== null && view.status !== "exists" ? view.status : null;
  // tl2573: a click re-verifies through the cache, then either opens the
  // resolved absolute path or names the reason — never a silent dead click.
  const openResolved = useCallback(async () => {
    const latest = resolved !== null ? view : await verify();
    if (latest && latest.status === "exists" && latest.path) {
      const openPath = localPathFromHref(localPathHref(latest.path)) ?? latest.path;
      void app.OpenLocalPath(openPath).catch((error) => {
        showToast(t("localPath.openFailed", { path: openPath, error: localPathErrorText(error) }), "error");
      });
      return;
    }
    showToast(t("localPath.openFailed", {
      path: latest?.path || relPath,
      // An unavailable probe says "cannot verify yet" — never "not found".
      error: latest ? linkProblemText(latest.status) : t("richLink.unverified"),
    }), "error");
  }, [relPath, resolved, showToast, verify, view]);
  // tl1158 contract for an AUTO chip: it only shows once the probe said
  // "exists" — a failed / unavailable probe degrades to plain text, never a
  // dead-looking chip. An explicit link keeps its chip (the backend decides
  // at click time) and only shows a warning when the probe named a reason.
  const unavailable = state.state === "unavailable";
  if (!relPath || (auto && (problem !== null || unavailable))) {
    return <span>{children}</span>;
  }
  if (resolved !== null) {
    return <LocalPathMarkdownLink href={localPathHref(resolved)} path={resolved} auto={auto}>{children}</LocalPathMarkdownLink>;
  }
  const reason = problem !== null ? linkProblemText(problem) : "";
  const title = reason ? `${relPath}\n${reason}` : relPath;
  // Probe pending: optimistic chip with the 1138 visual, clicks deferred to the
  // probe outcome (no dead click, no premature open). An explicit link whose
  // target did not resolve keeps the chip with its warning and a reduced menu
  // (copy the original address only).
  return (
    <>
      <a
        ref={anchorRef}
        className={`md-rich-link md-rich-link--local${problem !== null ? " md-rich-link--invalid" : ""}`}
        href={href}
        title={title}
        data-path-kind="file"
        data-link-state={problem ?? undefined}
        data-link-auto={auto ? "true" : undefined}
        onMouseEnter={refreshIfStale}
        onFocus={refreshIfStale}
        onClick={(event) => {
          event.preventDefault();
          void openResolved();
        }}
        onAuxClick={(event) => {
          if (event.button !== 1) return;
          event.preventDefault();
          void openResolved();
        }}
        onMouseDown={(event) => {
          if (event.button === 1) event.preventDefault();
        }}
        onContextMenu={problem !== null ? (event) => {
          if (selectionInsideAnchor(event)) return;
          event.preventDefault();
          event.stopPropagation();
          setMenuPoint(contextMenuPointFromEvent(event));
        } : undefined}
      >
        <File aria-hidden="true" size={13} strokeWidth={2} />
        <span className="md-rich-link__label">{children}</span>
        {problem !== null && <LinkWarning status={problem} title={title} />}
      </a>
      {problem !== null && (
        <ContextMenu
          open={menuPoint !== null}
          point={menuPoint}
          onClose={closeMenu}
          minWidth={220}
          ariaLabel={t("externalOpener.choose")}
          items={[{
            key: "copy-path",
            icon: <Copy size={13} />,
            label: t("projectTree.copyPath"),
            onSelect: () => {
              closeMenu();
              void writeClipboardText(relPath);
            },
          }]}
        />
      )}
    </>
  );
}

export function RichMarkdownLink({
  href,
  children,
  emptyTarget = false,
  auto = false,
}: {
  href?: string;
  children: ReactNode;
  /** tl2573: the Markdown source had `[title]()` — a genuinely empty target. */
  emptyTarget?: boolean;
  /** tl2573: linkified from bare text by remarkLocalPathLinks. */
  auto?: boolean;
}) {
  // tl2573: three inputs, one classification. An explicitly empty target is
  // named as such; a local file target (file URL, drive path, leading-slash
  // drive path, UNC, file-shaped relative path) goes to the local components;
  // everything else (web, anchor, mail, protocol URI, blocked protocol) keeps
  // the plain/web behaviour below — none of them is a local file or an empty
  // address. The web-branch hooks run first so their count never changes.
  const { showToast } = useToast();
  const github = parseGitHubLink(href);
  const repositoryHref = github ? null : parseGitHubRepositoryHref(href);
  const repositoryAnchorRef = useRef<HTMLAnchorElement>(null);
  const [menuPoint, setMenuPoint] = useState<ContextMenuPoint | null>(null);
  const closeMenu = useCallback(() => setMenuPoint(null), []);
  const copyText = useCallback((text: string) => {
    closeMenu();
    void writeClipboardText(text).then((copied) => {
      if (copied) showToast(t("richLink.copied"), "info");
      else showToast(t("richLink.copyFailed"), "error");
    });
  }, [closeMenu, showToast]);
  const menuItems = useMemo(
    () => richLinkMenuItems(href ?? "", github, closeMenu, copyText),
    [closeMenu, copyText, github, href],
  );
  const openMenu = (event: ReactMouseEvent<HTMLAnchorElement> | ReactKeyboardEvent<HTMLAnchorElement>) => {
    event.preventDefault();
    event.stopPropagation();
    setMenuPoint(contextMenuPointFromEvent(event));
  };

  if (emptyTarget) {
    return <EmptyTargetMarkdownLink>{children}</EmptyTargetMarkdownLink>;
  }
  // relpath:// is the dedicated scheme linkification uses for bare relative
  // paths (task 1158); it must never fall through to the plain anchor.
  const linkifiedRel = relativePathFromHref(href);
  if (linkifiedRel !== null) {
    return <RelativePathMarkdownLink href={href ?? ""} relPath={linkifiedRel} auto>{children}</RelativePathMarkdownLink>;
  }
  const target = classifyLocalLinkTarget(href);
  if (target.kind === "absolute") {
    return <LocalPathMarkdownLink href={href ?? ""} path={target.path} auto={auto}>{children}</LocalPathMarkdownLink>;
  }
  if (target.kind === "relative") {
    return <RelativePathMarkdownLink href={href ?? ""} relPath={target.path} auto={auto}>{children}</RelativePathMarkdownLink>;
  }

  const iconKind = classifyLinkIcon(href);
  const compactLabel = github && linkText(children) === href ? github.compactLabel : undefined;
  const accessibleLabel = github ? githubAccessibleLabel(github) : undefined;
  const handlers = {
    onClick: (event: ReactMouseEvent<HTMLAnchorElement>) => {
      event.preventDefault();
      openLink(href);
    },
    onAuxClick: (event: ReactMouseEvent<HTMLAnchorElement>) => {
      if (event.button !== 1) return;
      event.preventDefault();
      openLink(href);
    },
    onMouseDown: (event: ReactMouseEvent<HTMLAnchorElement>) => {
      if (event.button === 1) event.preventDefault();
    },
  };

  if (!iconKind) {
    return <a href={href} {...handlers}>{children}</a>;
  }

  return (
    <>
      <a
        ref={repositoryHref ? repositoryAnchorRef : undefined}
        aria-label={compactLabel ? accessibleLabel : undefined}
        aria-haspopup={repositoryHref ? "dialog" : undefined}
        className={`md-rich-link md-rich-link--${iconKind}`}
        href={href}
        title={github ? accessibleLabel : undefined}
        {...handlers}
        onContextMenu={openMenu}
        onKeyDown={(event) => {
          if (event.key !== "ContextMenu" && !(event.shiftKey && event.key === "F10")) return;
          openMenu(event);
        }}
      >
        <LinkMark kind={iconKind} />
        <span
          className="md-rich-link__label"
          data-display-label={compactLabel}
        >
          {children}
        </span>
      </a>
      {repositoryHref && <GitHubRepositoryPreview href={repositoryHref} openHref={href ?? repositoryHref} anchorRef={repositoryAnchorRef} />}
      <ContextMenu
        open={menuPoint !== null}
        point={menuPoint}
        items={menuItems}
        onClose={closeMenu}
        minWidth={200}
        ariaLabel={t("richLink.menuAriaLabel")}
      />
    </>
  );
}

export function parseGitHubRepositoryHref(href?: string): string | null {
  if (!href) return null;
  try {
    const url = new URL(href);
    if (url.protocol !== "https:" || !["github.com", "www.github.com"].includes(url.hostname.toLowerCase())) return null;
    const parts = url.pathname.split("/").filter(Boolean);
    if (parts.length !== 2 || parts.some((part) => part === "." || part === "..")) return null;
    return `https://github.com/${encodeURIComponent(decodeURIComponent(parts[0]))}/${encodeURIComponent(decodeURIComponent(parts[1]))}`;
  } catch {
    return null;
  }
}

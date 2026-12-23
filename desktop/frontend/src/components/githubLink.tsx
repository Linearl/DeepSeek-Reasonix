import { useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent, MouseEvent as ReactMouseEvent, ReactNode } from "react";
import { Copy, ExternalLink, File, Folder, FolderOpen, Hash, Mail, Save } from "lucide-react";
import { app, openExternal } from "../lib/bridge";
import { writeClipboardText } from "../lib/clipboard";
import { t } from "../lib/i18n";
import { localPathFromHref } from "../lib/localFileUrl";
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

function LocalPathMarkdownLink({
  href,
  path,
  children,
}: {
  href: string;
  path: string;
  children: ReactNode;
}) {
  const { showToast } = useToast();
  const [menuPoint, setMenuPoint] = useState<ContextMenuPoint | null>(null);
  const [openers, setOpeners] = useState<OpenersView>(PENDING_OPENERS);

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

  const openWith = useCallback((opener: ExternalOpenerView) => {
    closeMenu();
    void app.OpenLocalPathInExternalOpener(path, opener.id).catch((error) => {
      showToast(t("externalOpener.failed", { name: opener.name, error: localPathErrorText(error) }), "error");
    });
  }, [closeMenu, path, showToast]);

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
        onSelect: () => {
          closeMenu();
          openLink(href, showToast);
        },
      },
      {
        key: "reveal",
        icon: <FolderOpen size={13} />,
        label: t("externalOpener.reveal"),
        onSelect: () => {
          closeMenu();
          void app.RevealPath(path).catch((error) => {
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
        items: openWithItems,
      },
      { type: "separator" as const, key: "path-separator" },
      {
        key: "copy-path",
        icon: <Copy size={13} />,
        label: t("projectTree.copyPath"),
        onSelect: () => {
          closeMenu();
          void writeClipboardText(path);
        },
      },
      {
        key: "save-as",
        icon: <Save size={13} />,
        label: t("externalOpener.saveAs"),
        onSelect: () => {
          closeMenu();
          void app.SaveLocalPathAs(path).then((savedPath) => {
            if (savedPath) {
              showToast(t("externalOpener.saved", { path: savedPath }), "info");
            }
          }).catch((error) => {
            showToast(t("externalOpener.failed", { name: t("externalOpener.saveAs"), error: localPathErrorText(error) }), "error");
          });
        },
      },
    ];
  }, [closeMenu, href, openWith, openers, path, showToast]);

  // Task 1138: the chip carries a file-type hint — a trailing separator marks
  // a directory ("templates/", "D:\docs\"), anything else renders as a file.
  const isDirectoryHint = /[\\/]$/.test(path);
  return (
    <>
      <a
        className="md-rich-link md-rich-link--local"
        href={href}
        data-path-kind={isDirectoryHint ? "directory" : "file"}
        onClick={(event) => {
          event.preventDefault();
          closeMenu();
          openLink(href, showToast);
        }}
        onAuxClick={(event) => {
          if (event.button !== 1) return;
          event.preventDefault();
          openLink(href, showToast);
        }}
        onMouseDown={(event) => {
          if (event.button === 1) event.preventDefault();
        }}
        onContextMenu={(event) => {
          event.preventDefault();
          event.stopPropagation();
          setMenuPoint(contextMenuPointFromEvent(event));
          refreshOpeners();
        }}
      >
        {isDirectoryHint
          ? <Folder aria-hidden="true" size={13} strokeWidth={2} />
          : <File aria-hidden="true" size={13} strokeWidth={2} />}
        <span className="md-rich-link__label">{children}</span>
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
// existence and the anchor are decided by the authoritative backend probe
// ResolveOpenablePathForTab — it resolves the token against the session's
// project root (never the desktop process cwd) and stats the target. Three
// outcomes: resolved → the full LocalPathMarkdownLink chip (rich menu
// inherited); missing / probe failure / no tab context → plain text, never a
// dead-looking chip. Before the probe settles the chip renders optimistically
// and a click awaits the in-flight probe instead of doing nothing.
function RelativePathMarkdownLink({
  href,
  children,
}: {
  href: string;
  children: ReactNode;
}) {
  const { showToast } = useToast();
  const tabId = useContext(MarkdownImageTabContext);
  const relPath = relativePathFromHref(href);
  const [resolved, setResolved] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  const probeRef = useRef<Promise<string | null> | null>(null);

  useEffect(() => {
    if (!tabId || !relPath) {
      setFailed(true);
      return;
    }
    let cancelled = false;
    const probe = app.ResolveOpenablePathForTab(tabId, relPath)
      .then((absolute) => {
        if (cancelled) return null;
        if (absolute) setResolved(absolute);
        else setFailed(true);
        return absolute || null;
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
        return null;
      });
    probeRef.current = probe;
    return () => {
      cancelled = true;
    };
  }, [relPath, tabId]);

  const openResolved = useCallback(async () => {
    const absolute = await (probeRef.current ?? Promise.resolve(null));
    if (absolute) {
      openLink(localPathHref(absolute), showToast);
      return;
    }
    showToast(t("localPath.openFailed", { path: relPath ?? href, error: t("localPath.notFound") }), "error");
  }, [href, relPath, showToast]);

  if (!relPath || failed) {
    return <span>{children}</span>;
  }
  if (resolved !== null) {
    return <LocalPathMarkdownLink href={localPathHref(resolved)} path={resolved}>{children}</LocalPathMarkdownLink>;
  }
  // Probe pending: optimistic chip with the 1138 visual, clicks deferred to
  // the probe outcome (no dead click, no premature open).
  return (
    <a
      className="md-rich-link md-rich-link--local"
      href={href}
      data-path-kind="file"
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
    >
      <File aria-hidden="true" size={13} strokeWidth={2} />
      <span className="md-rich-link__label">{children}</span>
    </a>
  );
}

export function RichMarkdownLink({
  href,
  children,
}: {
  href?: string;
  children: ReactNode;
}) {
  // Menu state lives here so web/mail links get a context menu; local file
  // links keep their own richer menu inside LocalPathMarkdownLink below.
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

  const local = localPathFromHref(href);
  if (local !== null) {
    return <LocalPathMarkdownLink href={href ?? ""} path={local} children={children} />;
  }
  if (relativePathFromHref(href) !== null) {
    return <RelativePathMarkdownLink href={href ?? ""}>{children}</RelativePathMarkdownLink>;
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

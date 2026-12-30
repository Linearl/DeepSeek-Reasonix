// Canonical parsing and validation for local file URLs used by Markdown links.

export function hasDisallowedWindowsPathSyntax(path: string): boolean {
  const slashPath = path.replace(/\\/g, "/");
  if (slashPath.includes("\0")) return true;
  if (/^\/\/[.?](?:\/|$)/.test(slashPath)) return true;
  const isDrivePath = /^[A-Za-z]:\//.test(slashPath);
  const isUncPath = slashPath.startsWith("//");
  if (!isDrivePath && !isUncPath) return false;
  const remainder = slashPath.slice(2);
  if (remainder.includes(":")) return true;
  return remainder.split("/").some((component) => {
    const base = component.trimEnd().replace(/\.+$/, "").split(".", 1)[0]?.toUpperCase() ?? "";
    return /^(?:CON|PRN|AUX|NUL|CLOCK\$|CONIN\$|CONOUT\$|COM[1-9¹²³]|LPT[1-9¹²³])$/.test(base);
  });
}

function hasDisallowedRawFileUrlSyntax(href: string): boolean {
  let rawPath: string;
  try {
    rawPath = decodeURIComponent(href.slice("file:".length)).replace(/\\/g, "/");
  } catch {
    return true;
  }
  // URL normalisation removes dot segments. Reject Windows device authorities
  // before constructing URL so file:////./PhysicalDrive0 cannot become the
  // apparently ordinary //PhysicalDrive0 UNC path.
  return /^\/\/[.?](?:\/|$)/.test(rawPath) || /^\/{4,}[.?](?:\/|$)/.test(rawPath);
}

/**
 * Returns the decoded filesystem path represented by a local file URL.
 * The scheme check is intentionally case-sensitive so `FILE:` cannot bypass
 * the Markdown URL allowlist and reach a browser or native opener.
 */
export function localPathFromHref(href?: string): string | null {
  if (!href || !href.startsWith("file://")) return null;
  if (hasDisallowedRawFileUrlSyntax(href)) return null;

  try {
    const url = new URL(href);
    if (url.protocol !== "file:") return null;
    if (url.username || url.password || url.port) return null;
    if (url.search || url.hash) return null;
    if (url.hostname === "." || url.hostname === "?") return null;

    let path = decodeURIComponent(url.pathname);
    if (url.hostname) path = `//${url.hostname}${path}`;

    // file:///D:/... has a URL root slash that is not part of the Windows
    // drive path. Multiple leading slashes are the slash-form UNC variant.
    if (/^\/[A-Za-z]:\//.test(path)) path = path.slice(1);
    if (path.startsWith("//")) path = `//${path.replace(/^\/+/, "")}`;
    if (hasDisallowedWindowsPathSyntax(path)) return null;
    if (/^[A-Za-z]:\//.test(path)) return path;
    if (!path.startsWith("/")) return null;
    return path;
  } catch {
    return null;
  }
}

export function isLocalFileHref(href?: string): boolean {
  return localPathFromHref(href) !== null;
}

// tl2573: an explicit Markdown link target is one of three inputs — a titled
// link, a bare path, a bare address. Before anything resolves it, classify the
// raw href so web pages, in-page anchors, mail, protocol URIs and blocked
// protocols are never mistaken for local files (or for an empty address).
export type LocalLinkTarget =
  | { kind: "absolute"; path: string }
  | { kind: "relative"; path: string }
  | { kind: "other" };

const SCHEME_RE = /^[A-Za-z][A-Za-z0-9+.-]*:/;
const DRIVE_PATH_RE = /^[A-Za-z]:[\\/]/;
const LEADING_SLASH_DRIVE_RE = /^\/[A-Za-z]:[\\/]/;
// CommonMark folds `\\` into `\`, so a UNC destination arrives with a single
// leading backslash. The leading server + share segments must both be present.
const FOLDED_UNC_RE = /^\\[^\\\s?<>*|:]+\\.+/;
const EXTENSION_RE = /^(?:.*[\\/])?[^\\/]*\.[A-Za-z0-9]{1,12}$/;
const MAX_LINK_TARGET_LENGTH = 1024;

function decodeTargetPath(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    // Malformed escapes (a literal `%` in a file name) keep the raw spelling.
    return value;
  }
}

function absoluteFromPlainPath(href: string): string | null {
  let path = href;
  if (LEADING_SLASH_DRIVE_RE.test(path)) path = path.slice(1);
  else if (FOLDED_UNC_RE.test(path)) path = "\\" + path;
  const isDrive = DRIVE_PATH_RE.test(path);
  // Only the backslash spelling counts as a plain UNC target. A leading "//"
  // is also how protocol-relative web URLs start, so that form stays a link.
  const isUnc = path.startsWith("\\\\");
  if (!isDrive && !isUnc) return null;
  if (hasDisallowedWindowsPathSyntax(path)) return null;
  return path;
}

function relativeFilePath(href: string): string | null {
  if (
    href.length > MAX_LINK_TARGET_LENGTH
    || href.startsWith("#")
    || href.startsWith("?")
    || href.startsWith("/")
    || href.startsWith("\\")
    || href.includes("://")
    || href.includes(":")
    || href.includes("\0")
  ) return null;
  if (!href.includes("/") && !href.includes("\\")) return null;
  // A directory spelling ("attachments/") or a file spelling ("docs/x.md"):
  // bare names without a separator stay ordinary relative addresses.
  if (!(href.endsWith("/") || href.endsWith("\\") || EXTENSION_RE.test(href))) return null;
  if (hasDisallowedWindowsPathSyntax(href)) return null;
  return href;
}

export function classifyLocalLinkTarget(href: string | undefined): LocalLinkTarget {
  if (!href) return { kind: "other" };
  // A file URL is already a well-formed URL: localPathFromHref decodes it
  // exactly once. Decoding here first would turn "%2520" (a literal "%20" in
  // a file name) into a space — a different file.
  const raw = href.trim();
  const local = raw !== "" ? localPathFromHref(raw) : null;
  if (local !== null) return { kind: "absolute", path: local };
  // Plain drive / UNC destinations arrive percent-encoded from the Markdown→
  // HAST link handler (non-ASCII, spaces, backslashes), so decode those.
  const trimmed = decodeTargetPath(raw).trim();
  if (!trimmed) return { kind: "other" };
  const absolute = absoluteFromPlainPath(trimmed);
  if (absolute !== null) return { kind: "absolute", path: absolute };
  if (SCHEME_RE.test(trimmed)) return { kind: "other" };
  const relative = relativeFilePath(trimmed);
  if (relative !== null) return { kind: "relative", path: relative };
  return { kind: "other" };
}

/** True when the href is an explicit local path that URL sanitisation must keep. */
export function isExplicitLocalPathHref(href: string | undefined): boolean {
  const target = classifyLocalLinkTarget(href);
  return target.kind === "absolute" || target.kind === "relative";
}

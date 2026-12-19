import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { RefObject } from "react";
import { createPortal } from "react-dom";
import { CircleDot, GitFork, Star, Users } from "lucide-react";
import { openExternal } from "../lib/bridge";
import { t } from "../lib/i18n";
import "./GitHubRepositoryPreview.css";

type Repo = {
  full_name: string;
  description: string | null;
  stargazers_count: number;
  forks_count: number;
  language: string | null;
  license: { spdx_id: string | null } | null;
  owner?: { avatar_url?: string } | null;
  open_issues_count?: number | null;
};
// tl2348: one segment of the language composition bar — a normalized byte share
// of the repository, colored with the GitHub Linguist palette. `other` marks the
// remainder bucket so the label is translated at render time, not cache time.
type LanguageShare = { name: string; percent: number; color: string; other?: boolean };
// tl2348: the enhancement payloads and the repo payload share one cache entry:
// a failed enhancement request is cached as null for the same TTL, so a repeat
// hover of a degraded repository never re-requests anything.
type Entry = { expires: number; repo: Repo; contributors: number | null; languages: LanguageShare[] | null };
const cache = new Map<string, Entry>();
const pending = new Map<string, Promise<Entry | null>>();
const MAX_CACHE_ENTRIES = 100;
// tl2348: the cache TTL must be at least one hour (task book) so the anonymous
// 60/h API budget is not drained by repeat hovers of the same repository.
const CACHE_TTL_MS = 3_600_000;
const REQUEST_TIMEOUT_MS = 8_000;
const keyOf = (href: string) => {
  const url = new URL(href);
  const host = url.hostname.toLowerCase().replace(/^www\./, "");
  return `${host}/${url.pathname.split("/").filter(Boolean).map((part) => part.toLowerCase()).join("/")}`;
};

// GitHub Linguist colors (github/linguist languages.yml) for the languages the
// /languages endpoint actually returns. Unknown names fall back to GitHub's gray.
const LINGUIST_COLORS: Record<string, string> = {
  "ActionScript": "#882B0F",
  "Assembly": "#6E4C13",
  "Batchfile": "#C1F12E",
  "C": "#555555",
  "C#": "#178600",
  "C++": "#f34b7d",
  "CMake": "#DA3434",
  "CoffeeScript": "#244776",
  "Clojure": "#db5855",
  "CSS": "#563d7c",
  "Dart": "#00B4AB",
  "Dockerfile": "#384d54",
  "Elixir": "#6e4a7e",
  "Erlang": "#B83998",
  "F#": "#b845fc",
  "GDScript": "#355570",
  "Go": "#00ADD8",
  "Groovy": "#4298b8",
  "Haskell": "#5e5086",
  "HTML": "#e34c26",
  "Java": "#b07219",
  "JavaScript": "#f1e05a",
  "Julia": "#a270ba",
  "Kotlin": "#A97BFF",
  "Lua": "#000080",
  "Makefile": "#427819",
  "Markdown": "#083fa1",
  "MATLAB": "#e16737",
  "Nix": "#7e7eff",
  "Objective-C": "#438eff",
  "Objective-C++": "#6866fb",
  "OCaml": "#ef7a08",
  "Pascal": "#E3F171",
  "Perl": "#0298c3",
  "PHP": "#4F5D95",
  "PowerShell": "#012456",
  "Python": "#3572A5",
  "QML": "#44a51c",
  "R": "#198CE7",
  "Ruby": "#701516",
  "Rust": "#dea584",
  "Scala": "#c22d40",
  "SCSS": "#c6538c",
  "Shell": "#89e051",
  "Smalltalk": "#596706",
  "Solidity": "#AA6746",
  "Swift": "#F05138",
  "TeX": "#3D6117",
  "TypeScript": "#3178c6",
  "VHDL": "#adb2cb",
  "Verilog": "#b2b7f8",
  "Vim Script": "#199f4b",
  "Visual Basic .NET": "#945db7",
  "Vue": "#41b883",
  "Zig": "#ec915c",
};
const FALLBACK_LANGUAGE_COLOR = "#8b949e";
// One slot is reserved for the "Other" remainder so a repository with many
// languages still shows a legible bar.
const MAX_LANGUAGE_SEGMENTS = 6;

function languageShares(payload: Record<string, number>): LanguageShare[] {
  const names = Object.keys(payload).filter((name) => typeof payload[name] === "number" && payload[name] > 0);
  const total = names.reduce((sum, name) => sum + payload[name], 0);
  if (names.length === 0 || total <= 0) return [];
  const ranked = names.map((name) => ({ name, percent: (payload[name] / total) * 100 })).sort((a, b) => b.percent - a.percent);
  const shares: LanguageShare[] = ranked.slice(0, MAX_LANGUAGE_SEGMENTS - 1).map((item) => ({
    name: item.name,
    percent: item.percent,
    color: LINGUIST_COLORS[item.name] ?? FALLBACK_LANGUAGE_COLOR,
  }));
  const rest = ranked.slice(MAX_LANGUAGE_SEGMENTS - 1);
  if (rest.length > 0) {
    shares.push({ name: "", percent: rest.reduce((sum, item) => sum + item.percent, 0), color: FALLBACK_LANGUAGE_COLOR, other: true });
  }
  return shares;
}

// Percentages in tooltips: integers above 10%, one decimal below, never "5.0%".
function formatShare(percent: number): string {
  const value = percent >= 10 ? Math.round(percent) : Math.round(percent * 10) / 10;
  return `${value}%`;
}

async function fetchJson<T>(url: string): Promise<T | null> {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), REQUEST_TIMEOUT_MS);
  try {
    const response = await fetch(url, { headers: { Accept: "application/vnd.github+json" }, credentials: "omit", referrerPolicy: "no-referrer", signal: controller.signal });
    if (!response.ok) return null;
    return (await response.json()) as T;
  } catch {
    return null;
  } finally {
    clearTimeout(timeout);
  }
}

// tl2348: contributor count via the contributors endpoint — `per_page=1` keeps
// the payload tiny while the Link header's rel=last page reveals the total;
// repos that fit on one page report the array length instead.
async function fetchContributorCount(owner: string, repo: string): Promise<number | null> {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), REQUEST_TIMEOUT_MS);
  try {
    const response = await fetch(`https://api.github.com/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/contributors?per_page=1`, { headers: { Accept: "application/vnd.github+json" }, credentials: "omit", referrerPolicy: "no-referrer", signal: controller.signal });
    if (!response.ok) return null;
    const link = response.headers.get("Link");
    if (link) {
      const last = /<[^>]*[?&]page=(\d+)[^>]*>;\s*rel="?last"?/.exec(link);
      if (last) return Number.parseInt(last[1], 10);
    }
    const list = (await response.json()) as unknown;
    return Array.isArray(list) ? list.length : null;
  } catch {
    return null;
  } finally {
    clearTimeout(timeout);
  }
}

async function fetchLanguageShares(owner: string, repo: string): Promise<LanguageShare[] | null> {
  const payload = await fetchJson<Record<string, number>>(`https://api.github.com/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/languages`);
  if (!payload || typeof payload !== "object") return null;
  return languageShares(payload);
}

async function loadRepo(href: string): Promise<Entry | null> {
  const key = keyOf(href), cached = cache.get(key);
  if (cached && cached.expires > Date.now()) return cached;
  if (pending.has(key)) return pending.get(key)!;
  const url = new URL(href), [owner, repo] = url.pathname.split("/").filter(Boolean);
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), REQUEST_TIMEOUT_MS);
  const request = Promise.all([
    fetch(`https://api.github.com/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`, { headers: { Accept: "application/vnd.github+json" }, credentials: "omit", referrerPolicy: "no-referrer", signal: controller.signal })
      .then(async (response) => {
        if (!response.ok) return null;
        const data = await response.json() as Repo;
        if (!data || typeof data.full_name !== "string") return null;
        return data;
      }),
    fetchContributorCount(owner, repo),
    fetchLanguageShares(owner, repo),
  ]).then(([data, contributors, languages]) => {
    if (!data) return null;
    const now = Date.now();
    for (const [entryKey, entry] of cache) if (entry.expires <= now) cache.delete(entryKey);
    if (cache.size >= MAX_CACHE_ENTRIES) cache.delete(cache.keys().next().value!);
    const entry: Entry = { expires: now + CACHE_TTL_MS, repo: data, contributors, languages };
    cache.set(key, entry);
    return entry;
  }).catch(() => null).finally(() => { clearTimeout(timeout); pending.delete(key); });
  pending.set(key, request);
  return request;
}

export function GitHubRepositoryPreview({ href, openHref, anchorRef }: { href: string; openHref: string; anchorRef: RefObject<HTMLAnchorElement | null> }) {
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const leaveTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const requestGeneration = useRef(0);
  const [entry, setEntry] = useState<Entry | null>(null);
  const [point, setPoint] = useState<{ top: number; left: number } | null>(null);
  const [visible, setVisible] = useState(false);
  const [active, setActive] = useState(false);
  const cardRef = useRef<HTMLDivElement>(null);
  const pointerOnCard = useRef(false);
  const dismiss = () => {
    requestGeneration.current++;
    if (timer.current) clearTimeout(timer.current);
    if (leaveTimer.current) clearTimeout(leaveTimer.current);
    pointerOnCard.current = false;
    setActive(false);
    setVisible(false); setPoint(null); setEntry(null);
  };
  const show = () => {
    setActive(true);
    if (leaveTimer.current) clearTimeout(leaveTimer.current);
    if (timer.current) clearTimeout(timer.current);
    const generation = ++requestGeneration.current;
    timer.current = setTimeout(async () => {
      const data = await loadRepo(href);
      if (generation !== requestGeneration.current || !data || !anchorRef.current) return;
      const rect = anchorRef.current.getBoundingClientRect();
      setEntry(data);
      setPoint({ top: Math.max(8, rect.bottom + 8), left: Math.min(Math.max(8, rect.left), Math.max(8, window.innerWidth - 328)) });
      setVisible(true);
    }, 400);
  };
  const hide = () => {
    if (timer.current) clearTimeout(timer.current);
    requestGeneration.current++;
    leaveTimer.current = setTimeout(() => { if (!pointerOnCard.current) dismiss(); }, 160);
  };
  useEffect(() => {
    const anchor = anchorRef.current;
    if (!anchor) return;
    const enter = () => show(), leave = () => hide();
    anchor.addEventListener("mouseenter", enter); anchor.addEventListener("mouseleave", leave);
    return () => {
      anchor.removeEventListener("mouseenter", enter); anchor.removeEventListener("mouseleave", leave);
      requestGeneration.current++;
      if (timer.current) clearTimeout(timer.current);
      if (leaveTimer.current) clearTimeout(leaveTimer.current);
    };
  }, [anchorRef, href]);
  useEffect(() => {
    if (!active) return;
    const escape = (event: KeyboardEvent) => { if (event.key === "Escape") dismiss(); };
    const close = () => dismiss();
    window.addEventListener("keydown", escape);
    window.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    window.addEventListener("blur", close);
    document.addEventListener("visibilitychange", close);
    return () => { window.removeEventListener("keydown", escape); window.removeEventListener("scroll", close, true); window.removeEventListener("resize", close); window.removeEventListener("blur", close); document.removeEventListener("visibilitychange", close); };
  }, [active]);
  useLayoutEffect(() => {
    if (!visible || !cardRef.current || !anchorRef.current || !point) return;
    const card = cardRef.current.getBoundingClientRect(), anchor = anchorRef.current.getBoundingClientRect();
    const below = anchor.bottom + 8;
    const top = below + card.height <= window.innerHeight - 8 ? below : Math.max(8, anchor.top - card.height - 8);
    const left = Math.min(Math.max(8, anchor.left), Math.max(8, window.innerWidth - card.width - 8));
    setPoint((current) => current && (current.top !== top || current.left !== left) ? { top, left } : current);
  }, [visible, entry, point]);
  if (!visible || !entry || !point) return null;
  const repo = entry.repo;
  const stats = [repo.stargazers_count != null && `★ ${repo.stargazers_count.toLocaleString()}`, repo.forks_count != null && `⑂ ${repo.forks_count.toLocaleString()}`, repo.language, repo.license?.spdx_id && repo.license.spdx_id !== "NOASSERTION" ? repo.license.spdx_id : null].filter(Boolean);
  const avatarUrl = typeof repo.owner?.avatar_url === "string" && repo.owner.avatar_url ? repo.owner.avatar_url : null;
  // tl2348: the four-cell grid always renders with the card — a missing value
  // (failed enhancement) shows a dash placeholder instead of a broken cell.
  const statCells: { icon: typeof Star; value: number | null; label: string }[] = [
    { icon: Users, value: entry.contributors, label: t("repoPreview.contributors") },
    { icon: CircleDot, value: repo.open_issues_count ?? null, label: t("repoPreview.issues") },
    { icon: Star, value: repo.stargazers_count ?? null, label: t("repoPreview.stars") },
    { icon: GitFork, value: repo.forks_count ?? null, label: t("repoPreview.forks") },
  ];
  const languages = entry.languages ?? [];
  const languageAria = languages.map((share) => `${share.other ? t("repoPreview.languageOther") : share.name} ${formatShare(share.percent)}`).join(", ");
  return createPortal(<div ref={cardRef} className="github-repo-preview" role="dialog" aria-label={`GitHub repository ${repo.full_name}`} style={{ top: point.top, left: point.left }} onMouseEnter={() => { if (leaveTimer.current) clearTimeout(leaveTimer.current); pointerOnCard.current = true; }} onMouseLeave={() => { pointerOnCard.current = false; hide(); }}>
    <header><svg aria-hidden="true" fill="none" height="13" viewBox="0 0 24 24" width="13"><path d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3.3-.4 6.8-1.6 6.8-7A5.4 5.4 0 0 0 19.4 4 5 5 0 0 0 19.3.5S18.2.1 15 1.8a13.4 13.4 0 0 0-7 0C4.8.1 3.7.5 3.7.5A5 5 0 0 0 3.6 4a5.4 5.4 0 0 0-1.4 3.7c0 5.4 3.5 6.6 6.8 7A4.8 4.8 0 0 0 8 18v4" stroke="currentColor" strokeWidth="2" /></svg><span>github.com</span><a href={openHref} onClick={(event) => { event.preventDefault(); openExternal(openHref); }} onAuxClick={(event) => { if (event.button !== 1) return; event.preventDefault(); openExternal(openHref); }} onMouseDown={(event) => { if (event.button === 1) event.preventDefault(); }}>{t("richLink.openInBrowser")}</a></header>
    <div className="github-repo-preview__title-row">
      <strong>{repo.full_name}</strong>
      {avatarUrl && <img className="github-repo-preview__avatar" src={avatarUrl} alt="" loading="lazy" referrerPolicy="no-referrer" />}
    </div>
    {repo.description && <p>{repo.description}</p>}
    <div className="github-repo-preview__stats">
      {statCells.map((cell) => {
        const Icon = cell.icon;
        return (
          <div className="github-repo-preview__stat" key={cell.label}>
            <span className="github-repo-preview__stat-value"><Icon aria-hidden="true" size={12} strokeWidth={2} />{cell.value != null ? cell.value.toLocaleString() : "-"}</span>
            <span className="github-repo-preview__stat-label">{cell.label}</span>
          </div>
        );
      })}
    </div>
    {languages.length > 0 && <div className="github-repo-preview__languages" role="img" aria-label={languageAria}>
      {languages.map((share, index) => (
        <span
          className="github-repo-preview__language-segment"
          key={`${share.name}-${index}`}
          style={{ width: `${share.percent}%`, backgroundColor: share.color }}
          title={`${share.other ? t("repoPreview.languageOther") : share.name} ${formatShare(share.percent)}`}
        />
      ))}
    </div>}
    {stats.length > 0 && <footer>{stats.join(" · ")}</footer>}
  </div>, document.body);
}

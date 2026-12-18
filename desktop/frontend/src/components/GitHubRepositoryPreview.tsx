import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { RefObject } from "react";
import { createPortal } from "react-dom";
import { openExternal } from "../lib/bridge";
import { t } from "../lib/i18n";
import "./GitHubRepositoryPreview.css";

type Repo = { full_name: string; description: string | null; stargazers_count: number; forks_count: number; language: string | null; license: { spdx_id: string | null } | null };
const cache = new Map<string, { expires: number; value: Repo }>();
const pending = new Map<string, Promise<Repo | null>>();
const MAX_CACHE_ENTRIES = 100;
const keyOf = (href: string) => {
  const url = new URL(href);
  const host = url.hostname.toLowerCase().replace(/^www\./, "");
  return `${host}/${url.pathname.split("/").filter(Boolean).map((part) => part.toLowerCase()).join("/")}`;
};

async function loadRepo(href: string): Promise<Repo | null> {
  const key = keyOf(href), cached = cache.get(key);
  if (cached && cached.expires > Date.now()) return cached.value;
  if (pending.has(key)) return pending.get(key)!;
  const url = new URL(href), [owner, repo] = url.pathname.split("/").filter(Boolean);
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 8_000);
  const request = fetch(`https://api.github.com/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`, { headers: { Accept: "application/vnd.github+json" }, credentials: "omit", referrerPolicy: "no-referrer", signal: controller.signal })
    .then(async (response) => {
      if (!response.ok) return null;
      const data = await response.json() as Repo;
      if (!data || typeof data.full_name !== "string") return null;
      const now = Date.now();
      for (const [entryKey, entry] of cache) if (entry.expires <= now) cache.delete(entryKey);
      if (cache.size >= MAX_CACHE_ENTRIES) cache.delete(cache.keys().next().value!);
      cache.set(key, { expires: now + 600_000, value: data });
      return data;
    }).catch(() => null).finally(() => { clearTimeout(timeout); pending.delete(key); });
  pending.set(key, request);
  return request;
}

export function GitHubRepositoryPreview({ href, openHref, anchorRef }: { href: string; openHref: string; anchorRef: RefObject<HTMLAnchorElement | null> }) {
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const leaveTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const requestGeneration = useRef(0);
  const [repo, setRepo] = useState<Repo | null>(null);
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
    setVisible(false); setPoint(null); setRepo(null);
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
      setRepo(data);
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
  }, [visible, repo, point]);
  if (!visible || !repo || !point) return null;
  const stats = [repo.stargazers_count != null && `★ ${repo.stargazers_count.toLocaleString()}`, repo.forks_count != null && `⑂ ${repo.forks_count.toLocaleString()}`, repo.language, repo.license?.spdx_id && repo.license.spdx_id !== "NOASSERTION" ? repo.license.spdx_id : null].filter(Boolean);
  return createPortal(<div ref={cardRef} className="github-repo-preview" role="dialog" aria-label={`GitHub repository ${repo.full_name}`} style={{ top: point.top, left: point.left }} onMouseEnter={() => { if (leaveTimer.current) clearTimeout(leaveTimer.current); pointerOnCard.current = true; }} onMouseLeave={() => { pointerOnCard.current = false; hide(); }}>
    <header><svg aria-hidden="true" fill="none" height="13" viewBox="0 0 24 24" width="13"><path d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3.3-.4 6.8-1.6 6.8-7A5.4 5.4 0 0 0 19.4 4 5 5 0 0 0 19.3.5S18.2.1 15 1.8a13.4 13.4 0 0 0-7 0C4.8.1 3.7.5 3.7.5A5 5 0 0 0 3.6 4a5.4 5.4 0 0 0-1.4 3.7c0 5.4 3.5 6.6 6.8 7A4.8 4.8 0 0 0 8 18v4" stroke="currentColor" strokeWidth="2" /></svg><span>github.com</span><a href={openHref} onClick={(event) => { event.preventDefault(); openExternal(openHref); }} onAuxClick={(event) => { if (event.button !== 1) return; event.preventDefault(); openExternal(openHref); }} onMouseDown={(event) => { if (event.button === 1) event.preventDefault(); }}>{t("richLink.openInBrowser")}</a></header>
    <strong>{repo.full_name}</strong>{repo.description && <p>{repo.description}</p>}{stats.length > 0 && <footer>{stats.join(" · ")}</footer>}
  </div>, document.body);
}

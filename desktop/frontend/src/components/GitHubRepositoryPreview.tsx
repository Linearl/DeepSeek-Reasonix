import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ExternalLink } from "lucide-react";
import "./GitHubRepositoryPreview.css";

type Repo = { full_name: string; description: string | null; stargazers_count: number; forks_count: number; language: string | null; license: { spdx_id: string | null } | null };
const cache = new Map<string, { expires: number; value: Repo }>();
const pending = new Map<string, Promise<Repo | null>>();
const keyOf = (href: string) => href.toLowerCase().replace(/\/$/, "");

async function loadRepo(href: string): Promise<Repo | null> {
  const key = keyOf(href), cached = cache.get(key);
  if (cached && cached.expires > Date.now()) return cached.value;
  if (pending.has(key)) return pending.get(key)!;
  const url = new URL(href), [owner, repo] = url.pathname.split("/").filter(Boolean);
  const request = fetch(`https://api.github.com/repos/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}`, { headers: { Accept: "application/vnd.github+json" } })
    .then(async (response) => {
      if (!response.ok) return null;
      const data = await response.json() as Repo;
      if (!data || typeof data.full_name !== "string") return null;
      cache.set(key, { expires: Date.now() + 600_000, value: data });
      return data;
    }).catch(() => null).finally(() => pending.delete(key));
  pending.set(key, request);
  return request;
}

export function prefetchGitHubRepository(href: string) { void loadRepo(href); }

export function GitHubRepositoryPreview({ href }: { href: string }) {
  const anchorRef = useRef<HTMLAnchorElement | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const leaveTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [repo, setRepo] = useState<Repo | null>(null);
  const [point, setPoint] = useState<{ top: number; left: number } | null>(null);
  const [inside, setInside] = useState(false);
  const dismiss = () => { setInside(false); setPoint(null); setRepo(null); };
  const show = () => {
    if (leaveTimer.current) clearTimeout(leaveTimer.current);
    timer.current = setTimeout(async () => {
      const data = await loadRepo(href);
      if (!data || !anchorRef.current) return;
      const rect = anchorRef.current.getBoundingClientRect();
      setRepo(data);
      setPoint({ top: Math.min(Math.max(8, rect.bottom + 8), window.innerHeight - 180), left: Math.min(Math.max(8, rect.left), window.innerWidth - 330) });
      setInside(true);
    }, 400);
  };
  const hide = () => { if (timer.current) clearTimeout(timer.current); leaveTimer.current = setTimeout(() => { if (!inside) dismiss(); }, 120); };
  useEffect(() => {
    const anchor = document.querySelector<HTMLAnchorElement>(`a[href="${CSS.escape(href)}"]`);
    if (!anchor) return;
    anchorRef.current = anchor;
    const enter = () => show(), leave = () => hide();
    anchor.addEventListener("mouseenter", enter); anchor.addEventListener("mouseleave", leave);
    const key = (event: KeyboardEvent) => { if (event.key === "Escape") dismiss(); };
    const scroll = () => dismiss();
    window.addEventListener("keydown", key); window.addEventListener("scroll", scroll, true);
    return () => { anchor.removeEventListener("mouseenter", enter); anchor.removeEventListener("mouseleave", leave); window.removeEventListener("keydown", key); window.removeEventListener("scroll", scroll, true); if (timer.current) clearTimeout(timer.current); if (leaveTimer.current) clearTimeout(leaveTimer.current); };
  }, [href, inside]);
  if (!inside || !repo || !point) return null;
  const stats = [repo.stargazers_count != null && `★ ${repo.stargazers_count.toLocaleString()}`, repo.forks_count != null && `⑂ ${repo.forks_count.toLocaleString()}`, repo.language, repo.license?.spdx_id && repo.license.spdx_id !== "NOASSERTION" ? repo.license.spdx_id : null].filter(Boolean);
  return createPortal(<div className="github-repo-preview" role="dialog" aria-label={`GitHub repository ${repo.full_name}`} style={{ top: point.top, left: point.left }} onMouseEnter={() => { if (leaveTimer.current) clearTimeout(leaveTimer.current); setInside(true); }} onMouseLeave={dismiss}>
    <header><span aria-hidden="true">◉</span><span>github.com</span><a href={href} target="_blank" rel="noreferrer">打开 <ExternalLink size={12} /></a></header>
    <strong>{repo.full_name}</strong>{repo.description && <p>{repo.description}</p>}{stats.length > 0 && <footer>{stats.join(" · ")}</footer>}
  </div>, document.body);
}

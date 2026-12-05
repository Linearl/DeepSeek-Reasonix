// tl2032: sidebar PROJECT-row hover card. The topic rows already own a hover
// card (tl1769 lineage, .project-tree__hover-card); this module carries the
// project-row sibling: disk path (privacy-masked), session count, and the most
// recent session activity. Zero backend change — the catalog's topic listing
// (ListProjectTopics) already carries per-session lastActivityAt, so the two
// aggregates are computed client-side along the existing pagination cursor.
// Card visual contract: reuse the SAME .project-tree__hover-card container as
// the topic card (tl2033's conversation-row card shares this family too, so
// the sidebar never grows a second hover style).
import { app } from "./bridge";
import { formatRelativeAgeLabel } from "./durationFormat";
import type { Translator } from "./i18n";
import type { ProjectNode, ProjectTopicPage, ProjectTopicPageRequest } from "./types";

// Aggregate payload behind the three card lines. lastActivityAt is 0 when the
// project carries no dated session (line omitted, never rendered as epoch).
export type ProjectSessionStats = {
  sessionCount: number;
  lastActivityAt: number;
};

// ── Path privacy mask ────────────────────────────────────────────────────────
// tl2032 隐私截断惯例：卡片公开悬浮展示磁盘绝对路径，用户名段脱敏。
// 识别三种家目录形态的「用户段」并替换为 …：
//   Windows  C:\Users\<name>\...   → C:\Users\…\...
//   macOS    /Users/<name>/...     → /Users/…/...
//   Linux    /home/<name>/...      → /home/…/...
// 什么都不做的形态（已是缩写）：~/... （树内 root 常态）、无 Users/home 段的
// 盘根/工作盘路径（D:\work\...）、root 为空。只折叠第一段（家目录的用户段），
// 项目子树内的同名目录不受影响。
export function maskProjectPath(path: string): string {
  const trimmed = (path ?? "").trim();
  if (!trimmed) return "";
  // Windows: ^<drive>:\Users\<segment>  （正向前视保住分隔符，段内禁 \ /）
  let masked = trimmed.replace(/^([A-Za-z]:\\Users\\)([^\\]+)/, "$1…");
  if (masked === trimmed) {
    // POSIX /Users/<segment> 或 /home/<segment>（避免把 /Users 匹配成前缀歧义，
    // 段内禁 /；/home 与 /Users 互斥所以一次正则交替即可）。
    masked = trimmed.replace(/^\/(Users|home)\/([^/]+)/, "/$1/…");
  }
  return masked;
}

// ── Aggregation (pure) ───────────────────────────────────────────────────────
// Fold already-fetched topic pages into the card stats. Sessions without any
// timestamp contribute to the count only; the activity max ignores them, so a
// single dated session keeps the line truthful.
export function projectSessionStatsFromPages(pages: readonly ProjectNode[][]): ProjectSessionStats {
  let sessionCount = 0;
  let lastActivityAt = 0;
  for (const page of pages) {
    for (const node of page ?? []) {
      if (!node) continue;
      sessionCount += 1;
      const at = node.lastActivityAt || node.createdAt || 0;
      if (at > lastActivityAt) lastActivityAt = at;
    }
  }
  return { sessionCount, lastActivityAt };
}

// ── Loader (paginated full pull + 30s TTL cache + in-flight dedup) ──────────
// Hover is a high-frequency gesture: the 30s TTL keeps repeated hovers on the
// same project from stampeding the catalog, and the in-flight promise makes a
// second hover on the same project join the first pull instead of racing it.
// The cache is in-memory only (per window) — a project-tree:changed-v2 event
// already drives the tree refresh, and a ≤30s stale activity label on an
// ephemeral hover card is acceptable by construction (the card itself is not
// a persistent surface). listTopics is injected so tests drive fake pages.
export type ProjectHoverStatsLoader = {
  load: (scope: "global" | "project", workspaceRoot: string) => Promise<ProjectSessionStats>;
  clear: () => void;
};

const PROJECT_HOVER_STATS_TTL_MS = 30_000;
const PROJECT_HOVER_PAGE_LIMIT = 200; // catalog MaxLimit — fewest calls per pull

type CacheEntry = { stats: ProjectSessionStats; fetchedAt: number };

export function createProjectHoverStatsLoader(listTopics: (req: ProjectTopicPageRequest) => Promise<ProjectTopicPage>): ProjectHoverStatsLoader {
  const cache = new Map<string, CacheEntry>();
  const inflight = new Map<string, Promise<ProjectSessionStats>>();

  const pull = async (key: string, scope: "global" | "project", workspaceRoot: string): Promise<ProjectSessionStats> => {
    const pages: ProjectNode[][] = [];
    let cursor = "";
    for (;;) {
      const page = await listTopics({ scope, workspaceRoot, cursor, limit: PROJECT_HOVER_PAGE_LIMIT, query: "", timeFilter: "", sortMode: "updated" });
      pages.push(page.items ?? []);
      if (!page.nextCursor) break;
      cursor = page.nextCursor;
    }
    const stats = projectSessionStatsFromPages(pages);
    cache.set(key, { stats, fetchedAt: Date.now() });
    return stats;
  };

  return {
    load: (scope, workspaceRoot) => {
      const key = `${scope}|${workspaceRoot}`;
      const cached = cache.get(key);
      if (cached && Date.now() - cached.fetchedAt < PROJECT_HOVER_STATS_TTL_MS) {
        return Promise.resolve(cached.stats);
      }
      const existing = inflight.get(key);
      if (existing) return existing;
      const pending = pull(key, scope, workspaceRoot).finally(() => {
        inflight.delete(key);
      });
      inflight.set(key, pending);
      return pending;
    },
    clear: () => {
      cache.clear();
      inflight.clear();
    },
  };
}

// Shared component-level instance: ProjectTree mounts once per sidebar window,
// so one loader lives for the module's lifetime (cache is keyed per project).
export const projectHoverStatsLoader = createProjectHoverStatsLoader((req) => app.ListProjectTopics(req));

// ── Card model (pure) ────────────────────────────────────────────────────────
// Line contract mirrors the topic card family (title → detail rows → meta):
//   title      = project label
//   pathLine   = privacy-masked disk path ("" for remote rows — never shown)
//   metaLine   = "会话数 · 最近活跃" (either half may be absent)
export type ProjectHoverCardModel = {
  title: string;
  pathLine: string;
  metaLine: string;
};

export function projectHoverCardModel(node: ProjectNode, stats: ProjectSessionStats | null, t: Translator): ProjectHoverCardModel {
  const title = (node.label || node.root || "").trim();
  // Remote rows carry no local disk path (the workspace lives on the host);
  // they are also skipped by the scheduler, this is just belt-and-braces.
  const pathLine = node.remote ? "" : maskProjectPath(node.root ?? "");
  const parts: string[] = [];
  if (stats && stats.sessionCount > 0) {
    parts.push(t("projectTree.hoverCard.sessionCount", { n: String(stats.sessionCount) }));
  } else {
    parts.push(t("projectTree.hoverCard.noSessions"));
  }
  if (stats && stats.lastActivityAt > 0) {
    const age = formatRelativeAgeLabel(Math.max(0, Math.round((Date.now() - stats.lastActivityAt) / 1000)), t);
    parts.push(t("projectTree.hoverCard.lastActive", { time: age }));
  }
  return { title, pathLine, metaLine: parts.join(" · ") };
}

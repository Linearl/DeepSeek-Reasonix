package serve

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"context"
	"log/slog"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/organization"
	"reasonix/internal/store"
	"reasonix/internal/topicstate"
)

type sessionListEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Title      string `json:"title,omitempty"`
	Turns      int    `json:"turns,omitempty"`
	Current    bool   `json:"current,omitempty"`
	Running    bool   `json:"running,omitempty"`
	TakenOver  bool   `json:"takenOver,omitempty"`
	MtimeMilli int64  `json:"mtimeMilli"`
	// HeldBy reports lease ownership for clients: "me" (this serve
	// runtime holds it), "other" (another runtime, e.g. the desktop app,
	// holds it — write attempts will be rejected), or "" (free).
	HeldBy string `json:"heldBy,omitempty"`
	// Group is the session-group title the desktop sidebar files this
	// session under (organization.Group.Title), resolved from the topic's
	// branch-meta TopicID. Empty means unfiled. (20261214: GC-facing parity
	// with the desktop topic-group tree.)
	Group string `json:"group,omitempty"`
	// DesktopLabel is the desktop sidebar's session label (topic registry
	// Record.Title), resolved from the topic's branch-meta TopicID. Empty
	// means no registry entry. (20261215 tl2217: GC/桌面会话名一致性方案 b.)
	DesktopLabel string `json:"desktopLabel,omitempty"`
	// DesktopLabelSource is the registry Record.TitleSource: "manual" (user
	// renamed) or "auto" (generated). GC displays manual first. (20261215.)
	DesktopLabelSource string `json:"desktopLabelSource,omitempty"`
	// Organization is the protocol v2 organization projection (tl2610):
	// groupId/groupParentId/groupOrder/topicOrder/groupScope/
	// groupWorkspaceRoot, resolved from the session's real ownership scope via
	// organization.RosterProjection. Omitted when the roster is missing or
	// unreadable (never fabricated).
	Organization *organization.SessionOrg `json:"organization,omitempty"`
}

// LoadTopicLabels resolves the topic registry into a topicID -> (title, source)
// map. source is "manual" (user renamed) or "auto" (generated). Empty map when
// the registry is missing or unreadable. (20261215 tl2217: GC/桌面会话名一致性;
// 20261216: exported for desktop servepool virtual-project parity.)
func LoadTopicLabels(workspaceRoot string) map[string][2]string {
	out := map[string][2]string{}
	path := config.DesktopTopicStatePath(workspaceRoot)
	if path == "" {
		return out
	}
	ctx := context.Background()
	store, err := topicstate.Open(ctx, path)
	if err != nil {
		return out
	}
	defer store.Close()
	snapshot, err := store.Snapshot(ctx)
	if err != nil {
		return out
	}
	for id, record := range snapshot.Records {
		if record.Title != "" {
			out[id] = [2]string{record.Title, record.TitleSource}
		}
	}
	return out
}

// sessions lists saved sessions with event-log-aware titles and turn counts.
// Preview reads (which parse the transcript tail) run on a bounded worker
// pool so a directory with many/large sessions responds in ~max(per-session)
// instead of ~sum(per-session); titles never block on LLM generation
// (sessionTitleNonBlocking: cached/preview title now, LLM title next request).
func (s *Server) sessions(w http.ResponseWriter, r *http.Request) {
	ctrl := s.ctl()
	dir := ctrl.SessionDir()
	if dir == "" {
		writeJSON(w, []any{})
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSON(w, []any{})
		return
	}
	current := agent.CanonicalSessionPath(ctrl.SessionPath())
	running := map[string]bool{}
	s.detachedMu.Lock()
	for path, detached := range s.detached {
		running[filepath.Clean(path)] = controllerHasActiveRuntimeWork(detached.ctrl)
	}
	s.detachedMu.Unlock()

	// 20261214: resolve the desktop topic-group roster once per list call, so
	// every row can carry the session-group title it files under. The roster
	// lives in the shared organization store (same file the desktop reads).
	// tl2610: the shared projection resolves by real ownership (scope +
	// workspaceRoot + topicID), never by topicID alone.
	roster := organization.LoadProjection()
	fallbackRoot := ctrl.WorkspaceRoot()
	// 20261215 tl2217: resolve topic registry labels once per list call, so
	// every row can carry the desktop sidebar's session label. Lookup map:
	// topicID -> [title, source]. Missing registry entries stay empty.
	topicLabelByTopic := LoadTopicLabels(ctrl.WorkspaceRoot())

	type workItem struct {
		name  string
		path  string
		modNs int64
	}
	// Cheap state-derived fields stay on this goroutine; the preview read
	// (whole-file parse on cache miss) is the expensive part that parallelizes.
	rows := make([]sessionListEntry, 0, len(entries))
	jobs := make([]workItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !store.IsSessionTranscriptName(entry.Name()) {
			continue
		}
		path := agent.CanonicalSessionPath(filepath.Join(dir, entry.Name()))
		if agent.IsCleanupPending(path) {
			continue
		}
		mtime := agent.SessionContentModTime(path)
		cleanPath := agent.CanonicalSessionPath(path)
		row := sessionListEntry{
			Name:       strings.TrimSuffix(entry.Name(), ".jsonl"),
			Path:       path,
			Current:    cleanPath == current,
			Running:    running[cleanPath],
			TakenOver:  s.sessionMirrored(cleanPath) || leaseHeldByForeignRuntime(cleanPath),
			MtimeMilli: mtime.UnixMilli(),
		}
		if row.Current {
			row.Running = controllerHasActiveRuntimeWork(ctrl) && !row.TakenOver
		}
		if agent.SessionLeaseHeldByCurrentRuntime(path) {
			row.HeldBy = "me"
		} else if agent.SessionLeaseHeldByOtherRuntime(path) {
			row.HeldBy = "other"
		}
		// 20261214: attach the desktop topic-group title (organization.Group.Title)
		// so remote clients (GC) see the same grouping the desktop sidebar does.
		// loadBranchMetaCached is the cached sidecar reader (save_list.go).
		// tl2610: scope comes from the session's own branch-meta ownership, so a
		// global-scope row never inherits a project group's title (or vice versa).
		meta, hasMeta, metaErr := agent.LoadBranchMetaCached(path)
		scope, root := organization.SessionOwner("", "", fallbackRoot)
		topicID := ""
		if metaErr == nil && hasMeta {
			topicID = strings.TrimSpace(meta.TopicID)
			scope, root = organization.SessionOwner(meta.Scope, meta.WorkspaceRoot, fallbackRoot)
		}
		row.Organization = roster.Project(scope, root, topicID)
		if topicID != "" {
			row.Group = roster.GroupTitle(scope, root, topicID)
			if label, known := topicLabelByTopic[topicID]; known {
				row.DesktopLabel = label[0]
				row.DesktopLabelSource = label[1]
			}
		}
		rows = append(rows, row)
		jobs = append(jobs, workItem{name: entry.Name(), path: path, modNs: mtime.UnixNano()})
	}
	// One summary line, not one per row: this list can hold every session in the project, and
	// lease ownership is fork-only (upstream has no handoff). When a client sees a session it
	// cannot open, this is the line that says whether another runtime is holding it.
	if len(rows) > 0 {
		heldByMe, heldByOther := 0, 0
		for _, row := range rows {
			switch row.HeldBy {
			case "me":
				heldByMe++
			case "other":
				heldByOther++
			}
		}
		slog.Info("serve: session list ownership",
			"feature", "session-ownership", "sessions", len(rows),
			"heldByMe", heldByMe, "heldByOther", heldByOther)
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range jobs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			first, turns, cached := agent.SessionPreviewCached(jobs[i].path)
			if !cached {
				first, turns = agent.SessionPreview(jobs[i].path)
			}
			if turns > 0 {
				rows[i].Turns = turns
				rows[i].Title = s.sessionTitleNonBlocking(r.Context(), jobs[i].name, first, jobs[i].modNs)
			}
		}(i)
	}
	wg.Wait()
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	writeJSON(w, rows)
}

package organization

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Protocol v2 (docs/reasonix/design/RX-GC会话组织投影协议-v2-20261230.md)
// session/tab organization projection. This file is the ONE implementation
// every sender uses: internal/serve /sessions, desktop virtual/project
// /sessions (desktop/servepool_host.go) and the desktop gateway /tabs rows
// (desktop/gateway_tabs_bridge.go). The old per-package
// `loadSessionGroupTitles` topicID → title maps were scope-blind (first-seen
// across global then every project), which is how a project group title
// leaked into the Global view ("赤途"). Lookups here are keyed by the
// session's real ownership pair (scope, workspaceRoot, topicID) — never by
// topicID alone and never by group title.

const (
	// ScopeGlobal is the global workspace scope; its groups live on
	// File.GlobalGroups and carry no workspace root.
	ScopeGlobal = "global"
	// ScopeProject is a project scope; its groups live on Project.Groups and
	// must carry the project's workspace root.
	ScopeProject = "project"
)

// SessionOrg is the `organization` object carried on session and tab rows.
// Pointer fields serialize as JSON null (ungrouped / root group), matching the
// protocol's `string | null` / `integer | null` shapes.
type SessionOrg struct {
	GroupID       *string `json:"groupId"`
	GroupParentID *string `json:"groupParentId"`
	GroupOrder    *int    `json:"groupOrder"`
	// TopicOrder is the session's position inside its group (index into the
	// group's TopicIDs — the order the desktop renders), or its position in
	// the scope's ungrouped topic order when unfiled.
	TopicOrder         int     `json:"topicOrder"`
	GroupScope         string  `json:"groupScope"`
	GroupWorkspaceRoot *string `json:"groupWorkspaceRoot"`
}

// GroupPathEntry is one link of a group's display path (root → node).
type GroupPathEntry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// OrganizationGroup is one group node of GET /organization. The tree is
// returned flat with parentId + sibling order; empty groups are included so a
// client can render them without reconstructing them from session rows.
type OrganizationGroup struct {
	ID            string           `json:"id"`
	Title         string           `json:"title"`
	ParentID      *string          `json:"parentId"`
	Order         int              `json:"order"`
	Scope         string           `json:"scope"`
	WorkspaceRoot *string          `json:"workspaceRoot"`
	GroupPath     []GroupPathEntry `json:"groupPath,omitempty"`
}

// OrganizationTree is the GET /organization wire body.
type OrganizationTree struct {
	Groups []OrganizationGroup `json:"groups"`
}

type orgMembership struct {
	groupID    string
	title      string
	parentID   string
	groupOrder int
	topicOrder int
}

type scopeRoster struct {
	members    map[string]orgMembership
	topicOrder map[string]int
	tailOrder  int
	groups     []OrganizationGroup
}

type projectRoster struct {
	root   string
	roster scopeRoster
}

// RosterProjection is a read-only snapshot of the shared organization roster,
// prepared once per list call so every row projects through the same lookup.
type RosterProjection struct {
	available bool
	global    scopeRoster
	projects  []projectRoster
	tree      OrganizationTree
}

// NewProjection builds a projection from a File already in hand. The file is
// normalized exactly like LoadFile does (builtin roots stripped) so callers
// and persisted state agree.
func NewProjection(f File) *RosterProjection {
	f = StripBuiltinProjects(NormalizeFile(f))
	p := &RosterProjection{available: true}
	p.global = buildScopeRoster(f.GlobalGroups, f.GlobalTopics, f.GlobalPinnedTopics, ScopeGlobal, "")
	p.tree.Groups = append([]OrganizationGroup{}, p.global.groups...)
	for _, project := range f.Projects {
		root := NormalizeProjectRoot(project.Root)
		if root == "" {
			continue
		}
		roster := buildScopeRoster(project.Groups, project.Topics, project.PinnedTopics, ScopeProject, root)
		p.projects = append(p.projects, projectRoster{root: root, roster: roster})
		p.tree.Groups = append(p.tree.Groups, roster.groups...)
	}
	if p.tree.Groups == nil {
		p.tree.Groups = []OrganizationGroup{}
	}
	return p
}

// LoadProjection reads the shared roster through the mtime cache. When the
// roster file is missing or unreadable the projection is unavailable: the
// row-level `organization` is omitted and GET /organization answers an empty
// tree — never an error and never fabricated levels.
func LoadProjection() *RosterProjection {
	path := filepath.Join(dir(), ProjectsFile)
	b, err := os.ReadFile(path)
	if err != nil || !json.Valid(b) || strings.TrimSpace(string(b)) == "null" {
		return &RosterProjection{available: false, tree: OrganizationTree{Groups: []OrganizationGroup{}}}
	}
	return NewProjection(LoadFileCached())
}

// Available reports whether a readable roster backed this projection.
func (p *RosterProjection) Available() bool {
	return p != nil && p.available
}

// Tree returns the GET /organization payload (empty groups included).
func (p *RosterProjection) Tree() OrganizationTree {
	if p == nil || !p.available {
		return OrganizationTree{Groups: []OrganizationGroup{}}
	}
	if p.tree.Groups == nil {
		return OrganizationTree{Groups: []OrganizationGroup{}}
	}
	return OrganizationTree{Groups: append([]OrganizationGroup{}, p.tree.Groups...)}
}

// SessionOwner normalizes a session's real ownership pair for roster lookup.
// Stored branch-meta scope/root win when present; when they are absent (legacy
// sidecar-less rows) the listing context's fallbackRoot decides — a non-empty,
// non-builtin root is a project, everything else is the global scope.
func SessionOwner(scope, workspaceRoot, fallbackRoot string) (string, string) {
	scope = strings.TrimSpace(scope)
	root := strings.TrimSpace(workspaceRoot)
	switch scope {
	case ScopeProject:
		norm := NormalizeProjectRoot(root)
		if norm == "" {
			if fallback := NormalizeProjectRoot(fallbackRoot); fallback != "" && !IsBuiltinWorkspaceRoot(fallback) {
				norm = fallback
			}
		}
		return ScopeProject, norm
	case ScopeGlobal:
		return ScopeGlobal, ""
	}
	// Legacy sidecar without an explicit scope: a project-shaped root proves
	// project ownership; anything builtin/empty is global.
	if root != "" && !IsBuiltinWorkspaceRoot(root) {
		if norm := NormalizeProjectRoot(root); norm != "" {
			return ScopeProject, norm
		}
	}
	if fallback := NormalizeProjectRoot(fallbackRoot); fallback != "" && !IsBuiltinWorkspaceRoot(fallback) {
		return ScopeProject, fallback
	}
	return ScopeGlobal, ""
}

// Project builds the protocol v2 `organization` object for one session/tab
// row. scope/workspaceRoot must be the session's REAL ownership (see
// SessionOwner), not inferred from topicID or title. Returns nil when the
// roster is unavailable so the sender omits the field.
func (p *RosterProjection) Project(scope, workspaceRoot, topicID string) *SessionOrg {
	if p == nil || !p.available {
		return nil
	}
	scope, root := SessionOwner(scope, workspaceRoot, "")
	org := &SessionOrg{GroupScope: scope}
	if scope == ScopeProject && root != "" {
		r := root
		org.GroupWorkspaceRoot = &r
	}
	topicID = strings.TrimSpace(topicID)
	roster := p.rosterFor(scope, root)
	if topicID != "" {
		if member, ok := roster.members[topicID]; ok {
			gid := member.groupID
			org.GroupID = &gid
			if member.parentID != "" {
				pid := member.parentID
				org.GroupParentID = &pid
			}
			order := member.groupOrder
			org.GroupOrder = &order
			org.TopicOrder = member.topicOrder
			return org
		}
		if order, ok := roster.topicOrder[topicID]; ok {
			org.TopicOrder = order
			return org
		}
		org.TopicOrder = roster.tailOrder
		return org
	}
	org.TopicOrder = roster.tailOrder
	return org
}

// GroupTitle resolves the session-group title the desktop sidebar files the
// session under, using the same scope-aware lookup as Project. Empty when the
// roster is unavailable, the topic is unfiled, or the topic has no id.
func (p *RosterProjection) GroupTitle(scope, workspaceRoot, topicID string) string {
	if p == nil || !p.available {
		return ""
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return ""
	}
	scope, root := SessionOwner(scope, workspaceRoot, "")
	member, ok := p.rosterFor(scope, root).members[topicID]
	if !ok {
		return ""
	}
	return member.title
}

func (p *RosterProjection) rosterFor(scope, root string) scopeRoster {
	if scope != ScopeProject {
		return p.global
	}
	for i := range p.projects {
		if SameProjectRoot(p.projects[i].root, root) {
			return p.projects[i].roster
		}
	}
	return scopeRoster{}
}

func buildScopeRoster(groups []Group, topics, pinned []string, scope, workspaceRoot string) scopeRoster {
	normalized := NormalizeGroups(groups)
	known := make(map[string]bool, len(normalized))
	for _, group := range normalized {
		known[group.ID] = true
	}
	// Effective parent: a dangling pointer renders at top level on the
	// desktop (topLevelGroups filters on known ids), so the projection treats
	// it the same way — parentId null and sibling order among roots.
	effectiveParent := func(group Group) string {
		parent := strings.TrimSpace(group.Parent)
		if parent == "" || !known[parent] || parent == group.ID {
			return ""
		}
		return parent
	}
	// groupOrder is the group's position among its siblings in roster slice
	// order — exactly the order the desktop renders (topLevelGroups /
	// childGroups both filter the roster slice without re-sorting). No new
	// storage field is needed: the roster slice IS the persisted order.
	siblingCount := map[string]int{}
	nodes := make([]OrganizationGroup, 0, len(normalized))
	orderByID := make(map[string]int, len(normalized))
	for _, group := range normalized {
		parent := effectiveParent(group)
		order := siblingCount[parent]
		siblingCount[parent] = order + 1
		orderByID[group.ID] = order
		var parentPtr *string
		if parent != "" {
			p := parent
			parentPtr = &p
		}
		var rootPtr *string
		if scope == ScopeProject && workspaceRoot != "" {
			r := workspaceRoot
			rootPtr = &r
		}
		nodes = append(nodes, OrganizationGroup{
			ID: group.ID, Title: group.Title, ParentID: parentPtr,
			Order: order, Scope: scope, WorkspaceRoot: rootPtr,
		})
	}
	byID := make(map[string]Group, len(normalized))
	for _, group := range normalized {
		byID[group.ID] = group
	}
	for i := range nodes {
		nodes[i].GroupPath = groupPathEntries(byID, effectiveParent, nodes[i].ID)
	}

	members := map[string]orgMembership{}
	for i, group := range normalized {
		node := nodes[i]
		parentID := ""
		if node.ParentID != nil {
			parentID = *node.ParentID
		}
		for topicOrder, topicID := range group.TopicIDs {
			if _, seen := members[topicID]; seen {
				continue
			}
			members[topicID] = orgMembership{
				groupID:    group.ID,
				title:      group.Title,
				parentID:   parentID,
				groupOrder: orderByID[group.ID],
				topicOrder: topicOrder,
			}
		}
	}

	// Ungrouped order: the scope's persisted topic order list (GlobalTopics /
	// project.Topics — the list ReorderTopics writes; registration prepends
	// new topics at its head). Pinned-only topics follow the same list so a
	// topic present only in PinnedTopics still gets a deterministic slot.
	ordered := UniqueStrings(append(append([]string{}, topics...), pinned...))
	topicOrder := make(map[string]int, len(ordered))
	for i, topicID := range ordered {
		if _, seen := topicOrder[topicID]; !seen {
			topicOrder[topicID] = i
		}
	}
	return scopeRoster{
		members:    members,
		topicOrder: topicOrder,
		tailOrder:  len(ordered),
		groups:     nodes,
	}
}

func groupPathEntries(byID map[string]Group, effectiveParent func(Group) string, id string) []GroupPathEntry {
	var chain []GroupPathEntry
	seen := map[string]bool{}
	current := id
	for current != "" && !seen[current] {
		seen[current] = true
		group, ok := byID[current]
		if !ok {
			break
		}
		chain = append([]GroupPathEntry{{ID: group.ID, Title: group.Title}}, chain...)
		current = effectiveParent(group)
	}
	return chain
}

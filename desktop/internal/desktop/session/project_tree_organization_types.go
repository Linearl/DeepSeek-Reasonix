package session

// project_tree_organization_types.go — 包143 manage 簇二刷 M2 随件：分组域共享类型与常量
// （迁自根 project_tree_organization.go；分层归属=域服务）。
//
// manage_sessions 的宿主端口（ManageSessionsHost）需要给 roster 快照与删组计划命名，
// 故三处定义下沉到域包，根侧以别名保全全部既有引用（类型同一性不变，零行为变化）：
//   ProjectGroupsSnapshot / deleteGroupsPlan（→ DeleteGroupsPlan）/ maxSessionGroupDepth。
// project_tree_organization.go 的其余函数族仍留根；该域整体迁包时与本件合流。

import "reasonix/desktop/internal/desktop/tabcore"

// MaxSessionGroupDepth (task 892) caps nesting at a generous 64 levels:
// arbitrary depth is the point (simulating a company org chart), but an
// unbounded chain from corrupt data would make every ancestor walk — cycle
// check, tree render, cascade planning — quadratic, so a sanity cap stays.
// Cycles are prevented by the explicit ancestor walk in
// validateGroupHierarchy, not by the depth cap.
const MaxSessionGroupDepth = 64

// ProjectGroupsSnapshot is one read of a workspace's session-group roster:
// the groups plus the revision they were read at (the CAS token a versioned
// save hands back) and whether that save applied.
type ProjectGroupsSnapshot struct {
	Groups   []tabcore.DesktopGroup `json:"groups"`
	Revision uint64                 `json:"revision"`
	Applied  bool                   `json:"applied"`
}

// DeleteGroupsPlan describes what a group deletion will do before it does it —
// the proposal half of the task-892 safety contract (批量删组提案制).
type DeleteGroupsPlan struct {
	// Deleted lists the group ids the deletion removes.
	Deleted []string `json:"deleted"`
	// Promoted lists child groups re-parented onto the deleted group's parent
	// (or the top level) — the default, non-destructive semantics.
	Promoted []string `json:"promoted,omitempty"`
	// UnfiledTopics lists the topics that lose their group because the group
	// holding them is deleted. Topics are never deleted, only unfiled.
	UnfiledTopics []string `json:"unfiledTopics,omitempty"`
	// Batch marks a plan at or above the tool layer's blast-radius threshold;
	// the proposal response carries it so the caller shows the full list
	// before confirming (task 892 安全分级).
	Batch bool `json:"batch,omitempty"`
}

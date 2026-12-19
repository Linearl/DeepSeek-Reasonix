package session

// manage_sessions_groups.go — 会话分组操作族（tl2011 D 批纯移动拆分，源 manage_sessions.go）。
// Create/Rename/Delete/Reorder group、project group 五操作、roster/depth/views 投影、ManageSessionsList、RollbackManageOperation、equalProjectGroups。
// 逐字节搬运零变更；分层归属=域服务。

import (
	"encoding/json"
	"fmt"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
)

// ── session-group write operations ──────────────────────────────────────────

// mutateStage names which path a CAS loop exit took, so callers never have to
// infer the failure phase from nil-ness of the before snapshot (tl2358): the
// read failed, the mutate callback refused, the save itself errored, or five
// conflicts exhausted the loop.
type mutateStage int

const (
	mutateStageApplied    mutateStage = iota // the versioned save applied
	mutateStageUnchanged                     // the callback reported no change; nothing written
	mutateStageRejected                      // the callback refused (domain-level error)
	mutateStageReadError                     // reading the roster failed
	mutateStageWriteError                    // the save call itself failed
	mutateStageExhausted                     // five conflicts in a row; caller sees the retry error
)

// mutateAttempt carries one terminal loop exit: the attempt's result (this
// round's outcome — a conflicted round is discarded wholesale and its result
// never surfaces), the target group it computed, and the before/after rosters
// for logging.
type mutateAttempt[R any] struct {
	Result R
	Target tabcore.DesktopGroup
	Before []tabcore.DesktopGroup
	After  []tabcore.DesktopGroup
}

// mutateSessionGroupsCas is THE versioned retry loop of the session-group
// domain (tl2358): read snapshot, mutate, versioned save, retry on conflict.
// Every semantic writer (create/rename/delete/reorder/add/move/batch) goes
// through it, so the roster's CAS contract lives in exactly one place. The
// result type parameter lets each caller shape its per-attempt outcome; a
// conflicted attempt's result is dropped with the attempt, a save error hands
// THIS attempt's result back to the caller (never a previous round's).
func mutateSessionGroupsCas[R any](host ManageSessionsHost, scope, workspaceRoot, subject string, mutate func(groups []tabcore.DesktopGroup) (next []tabcore.DesktopGroup, target tabcore.DesktopGroup, result R, changed bool, err error)) (mutateAttempt[R], mutateStage, error) {
	scope, workspaceRoot, err := host.NormalizeOrganizationTarget(scope, workspaceRoot)
	if err != nil {
		return mutateAttempt[R]{}, mutateStageReadError, err
	}
	for attempt := 0; attempt < 5; attempt++ {
		snapshot, err := host.GetProjectGroups(scope, workspaceRoot)
		if err != nil {
			return mutateAttempt[R]{}, mutateStageReadError, err
		}
		before := append([]tabcore.DesktopGroup(nil), snapshot.Groups...)
		next, target, result, changed, err := mutate(append([]tabcore.DesktopGroup(nil), snapshot.Groups...))
		if err != nil {
			return mutateAttempt[R]{}, mutateStageRejected, err
		}
		if !changed {
			return mutateAttempt[R]{Result: result, Target: target, Before: before, After: before}, mutateStageUnchanged, nil
		}
		saved, err := host.SaveSessionGroupsVersioned(scope, workspaceRoot, snapshot.Revision, next)
		if err != nil {
			return mutateAttempt[R]{Result: result, Target: target, Before: before}, mutateStageWriteError, err
		}
		if saved.Applied {
			return mutateAttempt[R]{Result: result, Target: target, Before: before, After: saved.Groups}, mutateStageApplied, nil
		}
	}
	return mutateAttempt[R]{}, mutateStageExhausted, fmt.Errorf("session group %q: config changed concurrently, retry", subject)
}

// noResult is the result type for writers that only need the loop's error —
// a named stand-in for struct{} (a brace type argument trips the parser).
type noResult struct{}

// mutateSessionGroups applies one semantic change through the CAS loop and
// reports (target, before, after) for the operation log. Thin wrapper over
// mutateSessionGroupsCas preserving the exact per-stage return shape the four
// roster writers (create/rename/delete/reorder) have always seen.
func mutateSessionGroups(host ManageSessionsHost, scope, workspaceRoot, subject string, mutate func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error)) (tabcore.DesktopGroup, []tabcore.DesktopGroup, []tabcore.DesktopGroup, error) {
	attempt, stage, err := mutateSessionGroupsCas[noResult](host, scope, workspaceRoot, subject, func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, noResult, bool, error) {
		next, target, changed, err := mutate(groups)
		return next, target, noResult{}, changed, err
	})
	switch stage {
	case mutateStageApplied:
		return attempt.Target, attempt.Before, attempt.After, nil
	case mutateStageUnchanged:
		return attempt.Target, attempt.Before, attempt.Before, nil
	case mutateStageWriteError:
		return tabcore.DesktopGroup{}, attempt.Before, nil, err
	default: // rejected / read error / exhausted: no snapshot leaves the loop
		return tabcore.DesktopGroup{}, nil, nil, err
	}
}

// CreateSessionGroup creates an empty group, optionally nested under parentID.
// An unknown parent is rejected up front — creating an orphan would already
// fail the save-side validation, but failing here names the culprit.
func CreateSessionGroup(host ManageSessionsHost, scope, workspaceRoot, groupID, title, parentID string) (ManageSessionsGroupResult, error) {
	scope = manageSessionsScope(scope)
	groupID, title, parentID = strings.TrimSpace(groupID), strings.TrimSpace(title), strings.TrimSpace(parentID)
	if title == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("title is required")
	}
	if groupID == "" {
		groupID = "collab-" + strings.ToLower(title)
	}
	if parentID == groupID {
		return ManageSessionsGroupResult{}, fmt.Errorf("group %q cannot be its own parent", groupID)
	}
	result := ManageSessionsGroupResult{Kind: groupKindSession, Scope: scope, Root: workspaceRoot, GroupID: groupID, Title: title, Parent: parentID}
	_, before, after, err := mutateSessionGroups(host, scope, workspaceRoot, groupID, func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error) {
		for _, group := range groups {
			if strings.EqualFold(group.ID, groupID) {
				return nil, group, false, fmt.Errorf("group %q already exists (title %q)", groupID, group.Title)
			}
		}
		if parentID != "" {
			found := false
			for _, group := range groups {
				if strings.EqualFold(group.ID, parentID) {
					found = true
					break
				}
			}
			if !found {
				return nil, tabcore.DesktopGroup{}, false, fmt.Errorf("parent group %q does not exist", parentID)
			}
		}
		created := tabcore.DesktopGroup{ID: groupID, Title: title, Parent: parentID, TopicIDs: []string{}}
		return append(groups, created), created, true, nil
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_create", groupKindSession, scope, workspaceRoot, groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("group created but operation log failed: %w", logErr)
	}
	return result, nil
}

func logManageSessionsWrite(action, kind, scope, workspaceRoot, subject string, plan *DeleteGroupsPlan, before, after any, applied bool) (string, error) {
	op := ManageSessionsOperation{Action: action, Kind: kind, Scope: scope, WorkspaceRoot: workspaceRoot, Subject: subject, Plan: plan, Applied: applied}
	if before != nil {
		if raw, err := json.Marshal(before); err == nil {
			op.Before = raw
		}
	}
	if after != nil {
		if raw, err := json.Marshal(after); err == nil {
			op.After = raw
		}
	}
	return appendManageSessionsOp(op)
}

// RenameSessionGroup retitles a group, keeping id, parent and membership.
func RenameSessionGroup(host ManageSessionsHost, scope, workspaceRoot, groupID, title string) (ManageSessionsGroupResult, error) {
	scope = manageSessionsScope(scope)
	groupID, title = strings.TrimSpace(groupID), strings.TrimSpace(title)
	if groupID == "" || title == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("groupId and title are required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindSession, Scope: scope, Root: workspaceRoot, GroupID: groupID, Title: title}
	target, before, after, err := mutateSessionGroups(host, scope, workspaceRoot, groupID, func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error) {
		for i, group := range groups {
			if strings.EqualFold(group.ID, groupID) {
				if group.Title == title {
					return groups, group, false, nil
				}
				updated := group
				updated.Title = title
				groups[i] = updated
				return groups, updated, true, nil
			}
		}
		return nil, tabcore.DesktopGroup{}, false, fmt.Errorf("group %q not found", groupID)
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_rename", groupKindSession, scope, workspaceRoot, groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	result.Parent = target.Parent
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("group renamed but operation log failed: %w", logErr)
	}
	return result, nil
}

// DeleteSessionGroup implements the proposal flow (提案制): without confirm
// it returns the deletion plan and writes nothing; with confirm=true it
// executes the planned semantics — 升顶 default, cascade for the whole
// subtree. Sessions are unfiled, never deleted.
func DeleteSessionGroup(host ManageSessionsHost, scope, workspaceRoot, groupID string, cascade, confirm bool) (ManageSessionsGroupResult, error) {
	scope = manageSessionsScope(scope)
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("groupId is required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindSession, Scope: scope, Root: workspaceRoot, GroupID: groupID}
	snapshot, err := host.GetProjectGroups(scope, workspaceRoot)
	if err != nil {
		return result, err
	}
	plan, err := host.PlanGroupDeletion(snapshot.Groups, groupID, cascade)
	if err != nil {
		return result, err
	}
	plan.Batch = len(plan.Deleted)+len(plan.UnfiledTopics) >= manageSessionsBatchThreshold
	result.Plan = &plan
	if !confirm {
		// Proposal only: nothing is written, nothing is logged as a mutation.
		return result, nil
	}
	_, before, after, err := mutateSessionGroups(host, scope, workspaceRoot, groupID, func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error) {
		next, _, applyErr := host.ApplyGroupDeletion(groups, groupID, cascade)
		if applyErr != nil {
			return nil, tabcore.DesktopGroup{}, false, applyErr
		}
		return next, tabcore.DesktopGroup{}, true, nil
	})
	if err != nil {
		// The plan was computed against a stale roster; re-report so the
		// caller can re-propose against the fresh state.
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_delete", groupKindSession, scope, workspaceRoot, groupID, &plan, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("group deleted but operation log failed: %w", logErr)
	}
	return result, nil
}

// ReorderTopicInGroup moves one filed topic inside its group's member order —
// the manual order the sidebar drag produces. The topic must already be a
// member; index is clamped into range so a stale drag target cannot fail the
// write after the frontend already moved the row.
func ReorderTopicInGroup(host ManageSessionsHost, scope, workspaceRoot, topicID, groupID string, index int) (ManageSessionsGroupResult, error) {
	scope = manageSessionsScope(scope)
	topicID, groupID = strings.TrimSpace(topicID), strings.TrimSpace(groupID)
	if topicID == "" || groupID == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("topicId and groupId are required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindSession, Scope: scope, Root: workspaceRoot, GroupID: groupID}
	target, before, after, err := mutateSessionGroups(host, scope, workspaceRoot, groupID, func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error) {
		for i, group := range groups {
			if !strings.EqualFold(group.ID, groupID) {
				continue
			}
			pos := -1
			for j, member := range group.TopicIDs {
				if member == topicID {
					pos = j
					break
				}
			}
			if pos < 0 {
				return nil, group, false, fmt.Errorf("topic %q is not in group %q", topicID, groupID)
			}
			if index < 0 {
				index = 0
			}
			if index >= len(group.TopicIDs) {
				index = len(group.TopicIDs) - 1
			}
			if pos == index {
				return groups, group, false, nil
			}
			members := append([]string(nil), group.TopicIDs...)
			members = append(members[:pos], members[pos+1:]...)
			updated := group
			updated.TopicIDs = append(members[:index], append([]string{topicID}, members[index:]...)...)
			groups[i] = updated
			return groups, updated, true, nil
		}
		return nil, tabcore.DesktopGroup{}, false, fmt.Errorf("group %q not found", groupID)
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("reorder_session", groupKindSession, scope, workspaceRoot, topicID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	result.Title = target.Title
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("session reordered but operation log failed: %w", logErr)
	}
	return result, nil
}

// ── project-group catalog operations ────────────────────────────────────────

// projectGroupsRoster converts the project-group catalog into the shared
// tabcore.DesktopGroup shape so the subtree/deletion helpers serve both systems.
func projectGroupsRoster(groups []tabcore.DesktopProjectGroup) []tabcore.DesktopGroup {
	out := make([]tabcore.DesktopGroup, 0, len(groups))
	for _, group := range groups {
		out = append(out, tabcore.DesktopGroup{ID: group.ID, Title: group.Title, Parent: group.Parent})
	}
	return out
}

// applyProjectGroupDeletion plans and applies a catalog deletion through the
// shared helpers, then clears project pointers at the deleted ids (a project
// whose group vanished is unfiled, not deleted).
func applyProjectGroupDeletion(host ManageSessionsHost, f *tabcore.DesktopProjectFile, groupID string, cascade bool) (DeleteGroupsPlan, bool, error) {
	roster := projectGroupsRoster(f.ProjectGroups)
	plan, err := host.PlanGroupDeletion(roster, groupID, cascade)
	if err != nil {
		return plan, false, err
	}
	deleted := make(map[string]bool, len(plan.Deleted))
	for _, id := range plan.Deleted {
		deleted[id] = true
	}
	next, _, applyErr := host.ApplyGroupDeletion(roster, groupID, cascade)
	if applyErr != nil {
		return plan, false, applyErr
	}
	restored := make([]tabcore.DesktopProjectGroup, 0, len(next))
	originals := make(map[string]tabcore.DesktopProjectGroup, len(f.ProjectGroups))
	for _, group := range f.ProjectGroups {
		originals[group.ID] = group
	}
	for _, group := range next {
		original := originals[group.ID]
		original.Title = group.Title
		original.Parent = group.Parent
		restored = append(restored, original)
	}
	changed := !equalProjectGroups(restored, f.ProjectGroups)
	for i := range f.Projects {
		if deleted[strings.TrimSpace(f.Projects[i].ProjectGroup)] {
			f.Projects[i].ProjectGroup = ""
			changed = true
		}
	}
	f.ProjectGroups = restored
	return plan, changed, nil
}

func CreateProjectGroup(host ManageSessionsHost, groupID, title, parentID string) (ManageSessionsGroupResult, error) {
	groupID, title, parentID = strings.TrimSpace(groupID), strings.TrimSpace(title), strings.TrimSpace(parentID)
	if title == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("title is required")
	}
	if groupID == "" {
		groupID = "pgroup-" + strings.ToLower(title)
	}
	result := ManageSessionsGroupResult{Kind: groupKindProject, GroupID: groupID, Title: title, Parent: parentID}
	var before, after []tabcore.DesktopProjectGroup
	err := host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		before = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		for _, group := range f.ProjectGroups {
			if strings.EqualFold(group.ID, groupID) {
				return false, fmt.Errorf("project group %q already exists (title %q)", groupID, group.Title)
			}
		}
		if parentID != "" {
			found := false
			for _, group := range f.ProjectGroups {
				if strings.EqualFold(group.ID, parentID) {
					found = true
					break
				}
			}
			if !found {
				return false, fmt.Errorf("parent project group %q does not exist", parentID)
			}
		}
		candidate := append(append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...), tabcore.DesktopProjectGroup{ID: groupID, Title: title, Parent: parentID})
		if err := host.ValidateProjectGroups(candidate); err != nil {
			return false, err
		}
		f.ProjectGroups = candidate
		after = append([]tabcore.DesktopProjectGroup(nil), candidate...)
		return true, nil
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_create", groupKindProject, "", "", groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("project group created but operation log failed: %w", logErr)
	}
	return result, nil
}

func RenameProjectGroup(host ManageSessionsHost, groupID, title string) (ManageSessionsGroupResult, error) {
	groupID, title = strings.TrimSpace(groupID), strings.TrimSpace(title)
	if groupID == "" || title == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("groupId and title are required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindProject, GroupID: groupID, Title: title}
	var before, after []tabcore.DesktopProjectGroup
	err := host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		before = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		changed := false
		for i, group := range f.ProjectGroups {
			if !strings.EqualFold(group.ID, groupID) {
				continue
			}
			if group.Title == title {
				return false, nil
			}
			f.ProjectGroups[i].Title = title
			changed = true
			break
		}
		if !changed {
			return false, fmt.Errorf("project group %q not found", groupID)
		}
		after = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		return true, nil
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_rename", groupKindProject, "", "", groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("project group renamed but operation log failed: %w", logErr)
	}
	return result, nil
}

// DeleteProjectGroup mirrors DeleteSessionGroup's proposal flow on the
// catalog: plan without confirm, execute with it, default 升顶 / opt-in
// cascade, projects of deleted groups unfiled.
func DeleteProjectGroup(host ManageSessionsHost, groupID string, cascade, confirm bool) (ManageSessionsGroupResult, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("groupId is required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindProject, GroupID: groupID}
	f := host.LoadProjectsFile()
	plan, err := host.PlanGroupDeletion(projectGroupsRoster(f.ProjectGroups), groupID, cascade)
	if err != nil {
		return result, err
	}
	plan.Batch = len(plan.Deleted)+len(plan.UnfiledTopics) >= manageSessionsBatchThreshold
	result.Plan = &plan
	if !confirm {
		return result, nil
	}
	var before, after []tabcore.DesktopProjectGroup
	err = host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		before = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		appliedPlan, changed, applyErr := applyProjectGroupDeletion(host, f, groupID, cascade)
		if applyErr != nil {
			return false, applyErr
		}
		if !changed {
			return false, nil
		}
		plan = appliedPlan
		after = append([]tabcore.DesktopProjectGroup(nil), f.ProjectGroups...)
		return true, nil
	})
	if err != nil {
		return result, err
	}
	opID, logErr := logManageSessionsWrite("group_delete", groupKindProject, "", "", groupID, &plan, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("project group deleted but operation log failed: %w", logErr)
	}
	return result, nil
}

// SetProjectGroup writes one project→group assignment (tl2293, 治本件): the
// assignment lands in the project-group catalog's own store
// (desktop-projects.json Projects[].ProjectGroup via UpdateProjectsFile), the
// same file the manifest/tabs readers already consult — before this the
// frontend kept assignments in localStorage only, so the manifest carried
// the group keys with empty values and the GC-side grouping tree stayed
// blank (tl2266 根因实证). groupID "" (or whitespace) ungroups.
//
// Validation follows the catalog writers: the project root must be
// registered (an assignment for an unregistered root would never surface in
// the manifest) and a non-empty groupID must exist in the catalog — the
// canonical catalog spelling is stored so case drift cannot fork the
// reference. An unchanged write is a no-op (no file write, no event).
func SetProjectGroup(host ManageSessionsHost, root, groupID string) (ManageSessionsGroupResult, error) {
	root = NormalizeProjectRoot(root)
	groupID = strings.TrimSpace(groupID)
	if root == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("workspaceRoot is required")
	}
	result := ManageSessionsGroupResult{Kind: groupKindProjectAssign, Root: root, GroupID: groupID}
	var before, after map[string]string
	err := host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		index := -1
		for i, project := range f.Projects {
			if SameProjectRoot(project.Root, root) {
				index = i
				break
			}
		}
		if index < 0 {
			return false, fmt.Errorf("no project is registered at %s", root)
		}
		stored := groupID
		if stored != "" {
			found := false
			for _, group := range f.ProjectGroups {
				if strings.EqualFold(group.ID, stored) {
					stored = group.ID
					found = true
					break
				}
			}
			if !found {
				return false, fmt.Errorf("project group %q does not exist", groupID)
			}
		}
		if f.Projects[index].ProjectGroup == stored {
			return false, nil
		}
		before = projectAssignments(f)
		f.Projects[index].ProjectGroup = stored
		after = projectAssignments(f)
		return true, nil
	})
	if err != nil {
		return result, err
	}
	if before == nil {
		// The mutator reported no change (already assigned to that group):
		// applied stays false, nothing is logged or signalled — replaying the
		// localStorage migration over migrated entries must not fire a
		// metadata event per entry.
		return result, nil
	}
	opID, logErr := logManageSessionsWrite("project_move", groupKindProjectAssign, "", root, groupID, nil, before, after, true)
	result.Applied = true
	result.OpID = opID
	host.EmitManageSessionsWriteChanged()
	if logErr != nil {
		return result, fmt.Errorf("project moved but operation log failed: %w", logErr)
	}
	return result, nil
}

// projectAssignments collects the non-empty Projects[].ProjectGroup entries
// keyed by project root — the shared shape for the op-log snapshots and the
// list payload.
func projectAssignments(f *tabcore.DesktopProjectFile) map[string]string {
	out := make(map[string]string)
	for _, project := range f.Projects {
		if group := strings.TrimSpace(project.ProjectGroup); group != "" {
			out[project.Root] = group
		}
	}
	return out
}

// ── list ────────────────────────────────────────────────────────────────────

func manageSessionsGroupDepth(parents map[string]string, id string) int {
	depth := 0
	seen := map[string]bool{}
	for {
		parent, ok := parents[strings.TrimSpace(id)]
		if !ok || parent == "" || seen[parent] {
			return depth
		}
		seen[parent] = true
		depth++
		id = parent
	}
}

func manageSessionsGroupViews(groups []tabcore.DesktopGroup, titles map[string]string) []ManageSessionsGroupView {
	parents := make(map[string]string, len(groups))
	for _, group := range groups {
		parents[group.ID] = strings.TrimSpace(group.Parent)
	}
	out := make([]ManageSessionsGroupView, 0, len(groups))
	for order, group := range groups {
		view := ManageSessionsGroupView{
			ID: group.ID, Title: group.Title,
			ParentID: strings.TrimSpace(group.Parent),
			Depth:    manageSessionsGroupDepth(parents, group.ID),
			Order:    order,
			Topics:   make([]ManageSessionsTopicView, 0, len(group.TopicIDs)),
		}
		for i, topicID := range group.TopicIDs {
			view.Topics = append(view.Topics, ManageSessionsTopicView{TopicID: topicID, Title: titles[topicID], Order: i})
		}
		out = append(out, view)
	}
	return out
}

// ManageSessionsList builds the `list` payload: every roster's groups with
// nesting/order, the project-group catalog, and each session's membership.
func ManageSessionsList(host ManageSessionsHost) (ManageSessionsListResult, error) {
	f := host.LoadProjectsFile()
	result := ManageSessionsListResult{
		Groups:        map[string][]ManageSessionsGroupView{},
		ProjectGroups: []ManageSessionsProjectGroupView{},
		Sessions:      []ManageSessionsSessionView{},
	}
	appendRoster := func(key, workspaceRoot string, roster []tabcore.DesktopGroup) {
		titles := host.LoadTopicTitles(workspaceRoot)
		groups := host.FilterKnownGroupMembers(host.NonNilGroups(roster))
		result.Groups[key] = manageSessionsGroupViews(groups, titles)
		parents := make(map[string]string, len(groups))
		titlesByID := make(map[string]string, len(groups))
		for _, group := range groups {
			parents[group.ID] = strings.TrimSpace(group.Parent)
			titlesByID[group.ID] = group.Title
		}
		scope, wsRoot := "global", ""
		if key != "global" {
			scope, wsRoot = "project", workspaceRoot
		}
		for _, group := range groups {
			for order, topicID := range group.TopicIDs {
				view := ManageSessionsSessionView{TopicID: topicID, Title: titles[topicID], Scope: scope, WorkspaceRoot: wsRoot, GroupID: group.ID, Order: order}
				// GroupPath: root→leaf title chain.
				for id, guard := group.ID, 0; id != "" && guard < MaxSessionGroupDepth; guard++ {
					view.GroupPath = append([]string{titlesByID[id]}, view.GroupPath...)
					id = parents[id]
				}
				result.Sessions = append(result.Sessions, view)
			}
		}
	}
	appendRoster("global", "", f.GlobalGroups)
	for _, project := range f.Projects {
		appendRoster("project|"+project.Root, project.Root, project.Groups)
	}
	parents := make(map[string]string, len(f.ProjectGroups))
	for _, group := range f.ProjectGroups {
		parents[group.ID] = strings.TrimSpace(group.Parent)
	}
	for _, group := range f.ProjectGroups {
		result.ProjectGroups = append(result.ProjectGroups, ManageSessionsProjectGroupView{
			ID: group.ID, Title: group.Title,
			ParentID:  strings.TrimSpace(group.Parent),
			Depth:     manageSessionsGroupDepth(parents, group.ID),
			SortOrder: group.SortOrder,
		})
	}
	// tl2293: the assignment map rides the same pull as the catalog so the
	// frontend hydrates project→group from the store in one round trip.
	result.ProjectAssignments = projectAssignments(&f)
	return result, nil
}

// ── rollback ────────────────────────────────────────────────────────────────

// RollbackManageOperation restores the `before` snapshot of one logged write.
// There is no interlock against newer writes beyond the versioned save's own
// validation — rolling back an old op after later edits replays history, so
// callers should roll back the newest matching op promptly.
func RollbackManageOperation(host ManageSessionsHost, opID string) (ManageSessionsGroupResult, error) {
	opID = strings.TrimSpace(opID)
	if opID == "" {
		return ManageSessionsGroupResult{}, fmt.Errorf("opId is required")
	}
	ops, err := readManageSessionsOps()
	if err != nil {
		return ManageSessionsGroupResult{}, err
	}
	for i := len(ops) - 1; i >= 0; i-- {
		op := ops[i]
		if op.OpID != opID || !op.Applied || len(op.Before) == 0 {
			continue
		}
		result := ManageSessionsGroupResult{Kind: op.Kind, Scope: op.Scope, Root: op.WorkspaceRoot, GroupID: op.Subject}
		switch op.Kind {
		case groupKindSession:
			var before []tabcore.DesktopGroup
			if err := json.Unmarshal(op.Before, &before); err != nil {
				return result, fmt.Errorf("rollback %q: corrupt before snapshot: %w", opID, err)
			}
			if err := host.SaveSessionGroups(op.Scope, op.WorkspaceRoot, before); err != nil {
				return result, fmt.Errorf("rollback %q: %w", opID, err)
			}
		case groupKindProject:
			var before []tabcore.DesktopProjectGroup
			if err := json.Unmarshal(op.Before, &before); err != nil {
				return result, fmt.Errorf("rollback %q: corrupt before snapshot: %w", opID, err)
			}
			if err := host.ValidateProjectGroups(before); err != nil {
				return result, fmt.Errorf("rollback %q: %w", opID, err)
			}
			if err := host.UpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
				if equalProjectGroups(before, f.ProjectGroups) {
					return false, nil
				}
				f.ProjectGroups = append([]tabcore.DesktopProjectGroup(nil), before...)
				return true, nil
			}); err != nil {
				return result, fmt.Errorf("rollback %q: %w", opID, err)
			}
		default:
			return result, fmt.Errorf("rollback %q: unsupported kind %q", opID, op.Kind)
		}
		host.EmitManageSessionsWriteChanged()
		result.Applied = true
		if _, logErr := logManageSessionsWrite("rollback", op.Kind, op.Scope, op.WorkspaceRoot, opID, nil, nil, nil, true); logErr != nil {
			return result, fmt.Errorf("rollback applied but operation log failed: %w", logErr)
		}
		return result, nil
	}
	return ManageSessionsGroupResult{}, fmt.Errorf("operation %q not found in the manage-sessions log", opID)
}

func equalProjectGroups(left, right []tabcore.DesktopProjectGroup) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i].ID != right[i].ID || left[i].Title != right[i].Title || left[i].Parent != right[i].Parent || left[i].SortOrder != right[i].SortOrder {
			return false
		}
	}
	return true
}

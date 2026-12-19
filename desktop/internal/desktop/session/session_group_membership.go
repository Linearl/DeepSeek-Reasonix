package session

// session_group_membership.go — 会话分组「成员写入」域函数（tl2358）。
// 加入（AddTopicToGroup）从根 project_tree_organization.go 迁入：桌面入口保留
// 调用签名，重试策略由会话模块经 ManageSessionsHost 端口决定（复用
// mutateSessionGroups 的唯一版本重试循环）。
//
// 分层归属=域服务；域不落盘、不发信号、不写操作日志（这些仍由宿主保存路径与
// 调用方承担）。旧创建/改名/删除/重排四项的日志、快照与通知不受影响。
//
// 冲突后按标题查找不换锚（tl2358 核心）：目标 ID 与标题在进入重试循环前确定、
// 之后只读；找不到组时才局部推导 collab- 前缀 ID 用于「创建」，冲突重读绝不
// 沿用该临时 ID —— 否则并发写入者刚建的同名组会被无视，再建出一个重复同名组。

import (
	"fmt"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/textutil"
)

// findSessionGroup resolves the target group inside ONE snapshot: an explicit
// id matches by id only (a title match must not overrule it); without an id
// the title picks the first same-titled group in stored order. Trims and
// case-folds exactly like the root implementation it replaces.
func findSessionGroup(groups []tabcore.DesktopGroup, groupID, groupTitle string) int {
	for i, group := range groups {
		if groupID != "" {
			if strings.EqualFold(strings.TrimSpace(group.ID), groupID) {
				return i
			}
			continue
		}
		if strings.EqualFold(strings.TrimSpace(group.Title), groupTitle) {
			return i
		}
	}
	return -1
}

// deriveMissingGroup fills the id/title pair used to CREATE a group the lookup
// missed: collab- + lowercase title when only a title is known, and the id as a
// readable label when no title was given. The result is local to the creation —
// the lookup keeps addressing by the caller's original inputs, so a conflict
// reread still finds a concurrently created same-title group.
func deriveMissingGroup(groupID, groupTitle string) (string, string) {
	if groupID == "" {
		groupID = "collab-" + strings.ToLower(groupTitle)
	}
	if groupTitle == "" {
		// An id with no title is not a usable group label; fall back to the id
		// so the row is still readable in the sidebar.
		groupTitle = groupID
	}
	return groupID, groupTitle
}

// AddTopicToGroup files a topic into a collaboration group, creating the group
// when it does not exist yet (task 144). Grouping is organisational only: it
// uses the topic id, so renaming a session never moves it out of its group, and
// addressing still goes through the session's contact_id.
//
// groupID, when given, is authoritative: an existing group is matched by id, not
// by title. Matching on the title alone made two teams with the same name merge,
// and made a group renamed by the user unreachable.
//
// An add never removes old memberships — filing an already-grouped topic into a
// second group is left to the save-side validation, which refuses it.
func AddTopicToGroup(host ManageSessionsHost, scope, workspaceRoot, topicID, groupID, groupTitle string) error {
	topicID = strings.TrimSpace(topicID)
	groupID = strings.TrimSpace(groupID)
	groupTitle = strings.TrimSpace(groupTitle)
	if topicID == "" {
		return fmt.Errorf("topicId is required")
	}
	if groupID == "" && groupTitle == "" {
		return nil
	}
	_, _, _, err := mutateSessionGroups(host, scope, workspaceRoot, textutil.First(groupID, groupTitle), func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, bool, error) {
		target := findSessionGroup(groups, groupID, groupTitle)
		if target < 0 {
			createID, createTitle := deriveMissingGroup(groupID, groupTitle)
			created := tabcore.DesktopGroup{ID: createID, Title: createTitle, TopicIDs: []string{topicID}}
			return append(groups, created), created, true, nil
		}
		for _, member := range groups[target].TopicIDs {
			if member == topicID {
				return nil, groups[target], false, nil
			}
		}
		// Copy the backing array before appending: the snapshot's member slice
		// is shared with the host store, and an in-place append would corrupt
		// the pre-save snapshot the conflict reread depends on.
		members := append([]string(nil), groups[target].TopicIDs...)
		groups[target].TopicIDs = append(members, topicID)
		return groups, groups[target], true, nil
	})
	return err
}

// GroupContainsTopic reports whether a group lists the topic. Root tests and
// the check-fork-integrity anchor reference this helper by name.
func GroupContainsTopic(group tabcore.DesktopGroup, topicID string) bool {
	for _, member := range group.TopicIDs {
		if member == topicID {
			return true
		}
	}
	return false
}

// moveTopicResult is one move attempt's outcome (tl2358): a conflicted attempt
// discards it wholesale; a save error hands THIS attempt's removals back so
// the caller can report where the topic was being pulled from.
type moveTopicResult struct {
	Moved   tabcore.DesktopGroup
	Removed []string
	Already bool
}

// MoveTopicToGroup files a topic into a group AND removes it from every other
// group, so the session ends up in exactly one place (task 170).
//
// AddTopicToGroup only appends, and normalizeGroups keeps a topic in the FIRST
// group that lists it, so an append-only "move" leaves the session behind in
// its old group whenever that group is written first - the visible symptom is
// a session that appears in both groups, or that never leaves the old one.
//
// It returns the target group, the titles the session was removed from, and
// whether it was already filed there (in which case nothing is written).
//
// tl2358 (red stage): the lookup below is the faithful root implementation —
// including the stale generated id it reuses after a conflict; the fix lands
// with the green commit.
func MoveTopicToGroup(host ManageSessionsHost, scope, workspaceRoot, topicID, groupID, groupTitle string) (tabcore.DesktopGroup, []string, bool, error) {
	topicID = strings.TrimSpace(topicID)
	groupID = strings.TrimSpace(groupID)
	groupTitle = strings.TrimSpace(groupTitle)
	if topicID == "" {
		return tabcore.DesktopGroup{}, nil, false, fmt.Errorf("topicId is required")
	}
	if groupID == "" && groupTitle == "" {
		return tabcore.DesktopGroup{}, nil, false, fmt.Errorf("group or groupId is required")
	}
	out, stage, err := mutateSessionGroupsCas[moveTopicResult](host, scope, workspaceRoot, textutil.First(groupID, groupTitle), func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, moveTopicResult, bool, error) {
		removed := make([]string, 0, 1)
		target := -1
		for i, g := range groups {
			if groupID != "" {
				if strings.EqualFold(strings.TrimSpace(g.ID), groupID) {
					target = i
					break
				}
				continue
			}
			if strings.EqualFold(strings.TrimSpace(g.Title), groupTitle) {
				target = i
				break
			}
		}
		alreadyFiled := target >= 0 && GroupContainsTopic(groups[target], topicID)
		for i := range groups {
			if i == target || !GroupContainsTopic(groups[i], topicID) {
				continue
			}
			kept := make([]string, 0, len(groups[i].TopicIDs))
			for _, member := range groups[i].TopicIDs {
				if member != topicID {
					kept = append(kept, member)
				}
			}
			groups[i].TopicIDs = kept
			removed = append(removed, strings.TrimSpace(groups[i].Title))
		}
		if target < 0 {
			if groupID == "" {
				groupID = "collab-" + strings.ToLower(groupTitle)
			}
			if groupTitle == "" {
				// An id with no title is not a usable label; the sidebar shows
				// the id rather than an empty row.
				groupTitle = groupID
			}
			groups = append(groups, tabcore.DesktopGroup{ID: groupID, Title: groupTitle, TopicIDs: []string{topicID}})
			target = len(groups) - 1
		} else if !alreadyFiled {
			members := append([]string(nil), groups[target].TopicIDs...)
			groups[target].TopicIDs = append(members, topicID)
		}
		moved := groups[target]
		if alreadyFiled && len(removed) == 0 {
			// Nothing to write: the session is already only in the target group.
			return nil, moved, moveTopicResult{Moved: moved, Removed: nil, Already: true}, false, nil
		}
		return groups, moved, moveTopicResult{Moved: moved, Removed: removed, Already: alreadyFiled}, true, nil
	})
	switch stage {
	case mutateStageApplied:
		return out.Result.Moved, out.Result.Removed, out.Result.Already, nil
	case mutateStageUnchanged:
		return out.Result.Moved, nil, out.Result.Already, nil
	case mutateStageWriteError:
		// The save failed: hand back THIS attempt's removals and already-filed
		// flag, never a previous round's.
		return tabcore.DesktopGroup{}, out.Result.Removed, out.Result.Already, err
	default: // rejected / read error / exhausted: no output leaves the loop
		return tabcore.DesktopGroup{}, nil, false, err
	}
}

// BatchMoveTopicItem is the per-topic outcome of one batch attempt; the root
// adapter maps it onto the Wails-bound desktopBatchMoveToGroupItem unchanged.
type BatchMoveTopicItem struct {
	TopicID string
	OK      bool
	// AlreadyFiled: the topic was already only in the target group, so nothing
	// was written for it (same semantics as MoveTopicToGroup's third return).
	AlreadyFiled bool
	Error        string
}

// BatchMoveTopicOutcome is one batch attempt's outcome; Group stays zero until
// a round is confirmed (applied or unchanged).
type BatchMoveTopicOutcome struct {
	Items []BatchMoveTopicItem
	Group tabcore.DesktopGroup
}

// batchMoveRound is the loop's per-attempt result type for the batch writer.
type batchMoveRound struct {
	Items []BatchMoveTopicItem
	Group tabcore.DesktopGroup
}

// BatchMoveToGroup files several topics into one group AND removes each from
// every other group (MoveTopicToGroup's task-170 semantics, applied batch-wise).
// tl1240: the whole batch is ONE read-modify-write of the groups file — N
// single-topic CAS calls would race each other on the same file and amplify
// IO through retries. One CAS retry loop covers the batch like the single move.
//
// topicIDs must arrive trimmed/deduped in first-seen order (the root entry
// normalizes with normalizedBatchTopicIDs before calling in).
//
// tl2358 (red stage): faithful root implementation — including the in-place
// member append and the stale generated id reused after a conflict.
func BatchMoveToGroup(host ManageSessionsHost, scope, workspaceRoot string, topicIDs []string, groupID, groupTitle string) (BatchMoveTopicOutcome, error) {
	groupID = strings.TrimSpace(groupID)
	groupTitle = strings.TrimSpace(groupTitle)
	if len(topicIDs) == 0 {
		return BatchMoveTopicOutcome{Items: []BatchMoveTopicItem{}}, fmt.Errorf("topicId is required")
	}
	if groupID == "" && groupTitle == "" {
		return BatchMoveTopicOutcome{Items: []BatchMoveTopicItem{}}, fmt.Errorf("group or groupId is required")
	}
	// The ordered topic skeleton survives failed rounds: errors hand back the
	// bare list (flags recomputed per round), never a previous round's flags.
	skeleton := make([]BatchMoveTopicItem, 0, len(topicIDs))
	for _, topicID := range topicIDs {
		skeleton = append(skeleton, BatchMoveTopicItem{TopicID: topicID})
	}
	out, stage, err := mutateSessionGroupsCas[batchMoveRound](host, scope, workspaceRoot, textutil.First(groupID, groupTitle), func(groups []tabcore.DesktopGroup) ([]tabcore.DesktopGroup, tabcore.DesktopGroup, batchMoveRound, bool, error) {
		target := -1
		for i, g := range groups {
			if groupID != "" {
				if strings.EqualFold(strings.TrimSpace(g.ID), groupID) {
					target = i
					break
				}
				continue
			}
			if strings.EqualFold(strings.TrimSpace(g.Title), groupTitle) {
				target = i
				break
			}
		}
		if target < 0 {
			if groupID == "" {
				groupID = "collab-" + strings.ToLower(groupTitle)
			}
			if groupTitle == "" {
				// An id with no title is not a usable label; the sidebar shows
				// the id rather than an empty row.
				groupTitle = groupID
			}
			groups = append(groups, tabcore.DesktopGroup{ID: groupID, Title: groupTitle, TopicIDs: []string{}})
			target = len(groups) - 1
		}
		flags := make([]BatchMoveTopicItem, len(skeleton))
		copy(flags, skeleton)
		changed := false
		for idx := range flags {
			topicID := flags[idx].TopicID
			alreadyFiled := GroupContainsTopic(groups[target], topicID)
			removedFrom := 0
			for i := range groups {
				if i == target || !GroupContainsTopic(groups[i], topicID) {
					continue
				}
				kept := make([]string, 0, len(groups[i].TopicIDs))
				for _, member := range groups[i].TopicIDs {
					if member != topicID {
						kept = append(kept, member)
					}
				}
				groups[i].TopicIDs = kept
				removedFrom++
			}
			if !alreadyFiled {
				groups[target].TopicIDs = append(groups[target].TopicIDs, topicID)
			}
			flags[idx].AlreadyFiled = alreadyFiled && removedFrom == 0
			flags[idx].OK = true
			if !flags[idx].AlreadyFiled {
				changed = true
			}
		}
		moved := groups[target]
		return groups, moved, batchMoveRound{Items: flags, Group: moved}, changed, nil
	})
	switch stage {
	case mutateStageApplied, mutateStageUnchanged:
		return BatchMoveTopicOutcome{Items: out.Result.Items, Group: out.Result.Group}, nil
	case mutateStageWriteError:
		// Keep this round's per-topic flags; Group and the counters stay zero.
		return BatchMoveTopicOutcome{Items: out.Result.Items}, err
	default: // rejected / read error / exhausted: bare ordered ids only
		return BatchMoveTopicOutcome{Items: skeleton}, err
	}
}

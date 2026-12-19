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

package session

// session_group_membership.go — 会话分组「成员写入」域函数（tl2358）。
// 加入（AddTopicToGroup）从根 project_tree_organization.go 迁入：桌面入口保留
// 调用签名，重试策略由会话模块经 ManageSessionsHost 端口决定（复用
// mutateSessionGroups 的唯一版本重试循环）。
//
// 分层归属=域服务；域不落盘、不发信号、不写操作日志（这些仍由宿主保存路径与
// 调用方承担）。旧创建/改名/删除/重排四项的日志、快照与通知不受影响。

import (
	"fmt"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/textutil"
)

// AddTopicToGroup files a topic into a collaboration group, creating the group
// when it does not exist yet (task 144). Grouping is organisational only: it
// uses the topic id, so renaming a session never moves it out of its group, and
// addressing still goes through the session's contact_id.
//
// groupID, when given, is authoritative: an existing group is matched by id, not
// by title. Matching on the title alone made two teams with the same name merge,
// and made a group renamed by the user unreachable.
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
				// An id with no title is not a usable group label; fall back to
				// the id so the row is still readable in the sidebar.
				groupTitle = groupID
			}
			groups = append(groups, tabcore.DesktopGroup{ID: groupID, Title: groupTitle, TopicIDs: []string{topicID}})
			return groups, groups[len(groups)-1], true, nil
		}
		for _, member := range groups[target].TopicIDs {
			if member == topicID {
				return nil, groups[target], false, nil
			}
		}
		// 旧根实现原样：原地 append（共享底层数组）—— 红证阶段忠实保留。
		groups[target].TopicIDs = append(groups[target].TopicIDs, topicID)
		return groups, groups[target], true, nil
	})
	return err
}

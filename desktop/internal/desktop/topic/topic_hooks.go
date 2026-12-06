package topic

// topic_hooks.go — tl2013 分包 F1 批波1 随件：topic 域服务宿主回调 seam。
//
// 分层归属=域服务内 hook 面（tl2010e sink-hook / tl2011 session_hooks 先例）。
// nil 语义：包内裸测试未装配=无宿主降级（仅包内测试路径触达）；main 包
// （生产与包级测试）经 topic_hooks_wiring.go init 恒装，行为与迁移前逐字一致。
// 宿主面=tabs.go 侧 projects 文件读写与路径规整基座（loadProjectsFile/
// updateProjectsFile 持有 desktopProjectsFileMu 锁纪律——锁获取点留 main，
// 评估报告 §6-2 铁律），后续波 project 域迁移时由壳委托承接，hook 形态不变。

import (
	"fmt"

	"reasonix/desktop/internal/desktop/tabcore"
)

// HostHooks 是 main 侧宿主回调集合（struct 形态：10 个回调逐位错装在编译期不可见，
// 逐字段装配可读性优于 positional）。
type HostHooks struct {
	LoadProjectsFile         func() tabcore.DesktopProjectFile
	UpdateProjectsFile       func(func(*tabcore.DesktopProjectFile) (bool, error)) error
	NormalizeProjectRoot     func(string) string
	SameProjectRoot          func(string, string) bool
	ProjectIndexByRoot       func([]tabcore.DesktopProject, string) int
	ProjectRootExists        func(*tabcore.DesktopProjectFile, string) bool
	IsDefaultTopicTitle      func(string) bool
	CompleteTopicOrder       func([]string, []string) ([]string, error)
	GroupsWithoutTopic       func([]tabcore.DesktopGroup, string) ([]tabcore.DesktopGroup, bool)
	UnregisteredProjectError func(string) error
	DesktopSessionDir        func(string) string
	GlobalWorkspaceRoot      func() string
	TopicTitleFromText       func(string) string
}

var host HostHooks

// SetHostHooks 由 main init 装配（topic_hooks_wiring.go）。
func SetHostHooks(h HostHooks) { host = h }

func callLoadProjectsFile() tabcore.DesktopProjectFile {
	if host.LoadProjectsFile == nil {
		return tabcore.DesktopProjectFile{}
	}
	return host.LoadProjectsFile()
}

func callUpdateProjectsFile(mutator func(*tabcore.DesktopProjectFile) (bool, error)) error {
	if host.UpdateProjectsFile == nil {
		return errHostHookMissing("updateProjectsFile")
	}
	return host.UpdateProjectsFile(mutator)
}

func callNormalizeProjectRoot(root string) string {
	if host.NormalizeProjectRoot == nil {
		return root
	}
	return host.NormalizeProjectRoot(root)
}

func callSameProjectRoot(a, b string) bool {
	if host.SameProjectRoot == nil {
		return a == b
	}
	return host.SameProjectRoot(a, b)
}

func callProjectIndexByRoot(projects []tabcore.DesktopProject, root string) int {
	if host.ProjectIndexByRoot == nil {
		return -1
	}
	return host.ProjectIndexByRoot(projects, root)
}

func callProjectRootExists(f *tabcore.DesktopProjectFile, root string) bool {
	if host.ProjectRootExists == nil {
		return false
	}
	return host.ProjectRootExists(f, root)
}

func callIsDefaultTopicTitle(title string) bool {
	if host.IsDefaultTopicTitle == nil {
		return false
	}
	return host.IsDefaultTopicTitle(title)
}

func callCompleteTopicOrder(orderedTopicIDs, previous []string) ([]string, error) {
	if host.CompleteTopicOrder == nil {
		return previous, nil
	}
	return host.CompleteTopicOrder(orderedTopicIDs, previous)
}

func callGroupsWithoutTopic(groups []tabcore.DesktopGroup, topicID string) ([]tabcore.DesktopGroup, bool) {
	if host.GroupsWithoutTopic == nil {
		return groups, false
	}
	return host.GroupsWithoutTopic(groups, topicID)
}

func callUnregisteredProjectError(workspaceRoot string) error {
	if host.UnregisteredProjectError == nil {
		return errHostHookMissing("unregisteredProjectError")
	}
	return host.UnregisteredProjectError(workspaceRoot)
}

// errHostHookMissing：宿主未装配时的显式错误（生产路径 init 恒装不可达；
// 保留显式文案防静默吞写）。
func errHostHookMissing(name string) error {
	return fmt.Errorf("topic: host hook %q not wired (main init should have called SetHostHooks)", name)
}

func callDesktopSessionDir(root string) string {
	if host.DesktopSessionDir == nil {
		return ""
	}
	return host.DesktopSessionDir(root)
}

func callGlobalWorkspaceRoot() string {
	if host.GlobalWorkspaceRoot == nil {
		return ""
	}
	return host.GlobalWorkspaceRoot()
}

func callTopicTitleFromText(text string) string {
	if host.TopicTitleFromText == nil {
		return ""
	}
	return host.TopicTitleFromText(text)
}

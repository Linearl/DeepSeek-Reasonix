package session

// project_tree_order.go — 包144 tl2077 ①catalog 簇 C4 随件：项目树侧栏排序纯函数族
// （迁自根 tabs.go applyProjectTreeOrder/applyPinnedProjectOrder/projectTreeOrderKey
// 与 desktopGlobalOrderToken；分层归属=域服务）。token 常量真源随迁至本包，根侧
// tabs.go 经 `const desktopGlobalOrderToken = session.DesktopGlobalOrderToken`
// 别名续用（normalizeSidebarOrder/ReorderProjects 等留根消费点零改动）。

import (
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
)

// DesktopGlobalOrderToken marks the Global folder's position inside the saved
// sidebar order list (the token must never be path-compared against roots).
const DesktopGlobalOrderToken = "__global__"

func ProjectTreeOrderKey(node tabcore.ProjectNode) string {
	switch node.Kind {
	case "global_folder":
		return DesktopGlobalOrderToken
	case "project":
		return NormalizeProjectRoot(node.Root)
	default:
		return ""
	}
}

func ApplyProjectTreeOrder(nodes []tabcore.ProjectNode, order []string) []tabcore.ProjectNode {
	if len(order) == 0 {
		return nodes
	}
	byKey := make(map[string]tabcore.ProjectNode, len(nodes))
	for _, node := range nodes {
		key := ProjectTreeOrderKey(node)
		if key != "" {
			byKey[key] = node
		}
	}
	seen := make(map[string]bool, len(nodes))
	out := make([]tabcore.ProjectNode, 0, len(nodes))
	for _, value := range order {
		key := strings.TrimSpace(value)
		if key != DesktopGlobalOrderToken {
			key = NormalizeProjectRoot(key)
		}
		if key == "" || seen[key] {
			continue
		}
		node, ok := byKey[key]
		if !ok {
			continue
		}
		seen[key] = true
		out = append(out, node)
	}
	for _, node := range nodes {
		key := ProjectTreeOrderKey(node)
		if key != "" && seen[key] {
			continue
		}
		if key != "" {
			seen[key] = true
		}
		out = append(out, node)
	}
	return out
}

func ApplyPinnedProjectOrder(nodes []tabcore.ProjectNode, pinnedRoots []string) []tabcore.ProjectNode {
	pinnedRoots = tabcore.UniqueStrings(pinnedRoots)
	if len(pinnedRoots) == 0 {
		return nodes
	}
	byRoot := make(map[string]tabcore.ProjectNode, len(nodes))
	for _, node := range nodes {
		if node.Kind == "project" && node.Root != "" {
			byRoot[NormalizeProjectRoot(node.Root)] = node
		}
	}
	seen := make(map[string]bool, len(pinnedRoots))
	out := make([]tabcore.ProjectNode, 0, len(nodes))
	for _, root := range pinnedRoots {
		root = NormalizeProjectRoot(root)
		node, ok := byRoot[root]
		if !ok || seen[root] {
			continue
		}
		seen[root] = true
		out = append(out, node)
	}
	for _, node := range nodes {
		if node.Kind == "project" && node.Root != "" && seen[NormalizeProjectRoot(node.Root)] {
			continue
		}
		out = append(out, node)
	}
	return out
}

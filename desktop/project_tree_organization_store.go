package main

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"reasonix/internal/fileutil"
)

const (
	desktopProjectOrganizationFile    = "desktop-project-tree-organization.json"
	desktopProjectOrganizationVersion = 1
)

var desktopProjectOrganizationFileMu sync.Mutex

// Project-tree organization lives in a sidecar older Reasonix builds do not
// know about and therefore cannot rewrite. desktop-projects.json retains the
// inline fields for one-release interoperability, while this file is the
// durable source when a user temporarily downgrades and the old build saves.
type desktopProjectOrganization struct {
	Root             string         `json:"root,omitempty"`
	ManualTopicOrder bool           `json:"manualTopicOrder,omitempty"`
	TopicOrder       []string       `json:"topicOrder,omitempty"`
	Groups           []desktopGroup `json:"groups"`
	GroupsRevision   uint64         `json:"groupsRevision,omitempty"`
}

type desktopProjectOrganizationFileData struct {
	Version  int                          `json:"version"`
	Global   desktopProjectOrganization   `json:"global"`
	Projects []desktopProjectOrganization `json:"projects"`
}

func projectsFileHasOrganization(f desktopProjectFile) bool {
	if f.GlobalManualTopicOrder || len(f.GlobalGroups) > 0 || f.GlobalGroupsRevision > 0 {
		return true
	}
	for _, project := range f.Projects {
		if project.ManualTopicOrder || len(project.Groups) > 0 || project.GroupsRevision > 0 {
			return true
		}
	}
	return false
}

func organizationFromProjectsFile(f desktopProjectFile) desktopProjectOrganizationFileData {
	out := desktopProjectOrganizationFileData{
		Version: desktopProjectOrganizationVersion,
		Global: desktopProjectOrganization{
			ManualTopicOrder: f.GlobalManualTopicOrder,
			TopicOrder:       append([]string(nil), f.GlobalTopics...),
			Groups:           normalizeGroups(f.GlobalGroups),
			GroupsRevision:   f.GlobalGroupsRevision,
		},
		Projects: make([]desktopProjectOrganization, 0, len(f.Projects)),
	}
	for _, project := range f.Projects {
		out.Projects = append(out.Projects, desktopProjectOrganization{
			Root:             project.Root,
			ManualTopicOrder: project.ManualTopicOrder,
			TopicOrder:       append([]string(nil), project.Topics...),
			Groups:           normalizeGroups(project.Groups),
			GroupsRevision:   project.GroupsRevision,
		})
	}
	return out
}

func applyPersistedTopicOrder(current, persisted []string) []string {
	available := make(map[string]bool, len(current))
	for _, topicID := range current {
		available[topicID] = true
	}
	seen := make(map[string]bool, len(current))
	out := make([]string, 0, len(current))
	for _, topicID := range persisted {
		topicID = strings.TrimSpace(topicID)
		if topicID == "" || !available[topicID] || seen[topicID] {
			continue
		}
		seen[topicID] = true
		out = append(out, topicID)
	}
	for _, topicID := range current {
		if !seen[topicID] {
			seen[topicID] = true
			out = append(out, topicID)
		}
	}
	return out
}

func groupsWithoutDeletedTopics(groups []desktopGroup, deleted map[string]bool) []desktopGroup {
	out := normalizeGroups(groups)
	for index := range out {
		kept := out[index].TopicIDs[:0]
		for _, topicID := range out[index].TopicIDs {
			if !deleted[topicID] {
				kept = append(kept, topicID)
			}
		}
		out[index].TopicIDs = kept
	}
	return out
}

func applyProjectOrganization(f desktopProjectFile, organization desktopProjectOrganizationFileData) desktopProjectFile {
	deleted := make(map[string]bool, len(f.DeletedTopics))
	for _, topicID := range f.DeletedTopics {
		deleted[topicID] = true
	}
	f.GlobalManualTopicOrder = organization.Global.ManualTopicOrder
	if f.GlobalManualTopicOrder {
		f.GlobalTopics = applyPersistedTopicOrder(f.GlobalTopics, organization.Global.TopicOrder)
	}
	f.GlobalGroups = groupsWithoutDeletedTopics(organization.Global.Groups, deleted)
	f.GlobalGroupsRevision = organization.Global.GroupsRevision
	for _, persisted := range organization.Projects {
		index := projectIndexByRoot(f.Projects, persisted.Root)
		if index < 0 {
			continue
		}
		project := &f.Projects[index]
		project.ManualTopicOrder = persisted.ManualTopicOrder
		if project.ManualTopicOrder {
			project.Topics = applyPersistedTopicOrder(project.Topics, persisted.TopicOrder)
		}
		project.Groups = groupsWithoutDeletedTopics(persisted.Groups, deleted)
		project.GroupsRevision = persisted.GroupsRevision
	}
	return normalizeProjectsFile(f)
}

func loadProjectOrganizationFile() (desktopProjectOrganizationFileData, bool) {
	path := filepath.Join(desktopConfigDir(), desktopProjectOrganizationFile)
	b, err := readFileUTF8(path)
	if err != nil {
		return desktopProjectOrganizationFileData{}, false
	}
	var organization desktopProjectOrganizationFileData
	if json.Unmarshal(b, &organization) != nil || organization.Version != desktopProjectOrganizationVersion {
		return desktopProjectOrganizationFileData{}, false
	}
	if organization.Global.Groups == nil {
		organization.Global.Groups = []desktopGroup{}
	}
	return organization, true
}

func saveProjectOrganizationFile(f desktopProjectFile) error {
	desktopProjectOrganizationFileMu.Lock()
	defer desktopProjectOrganizationFileMu.Unlock()

	dir := desktopConfigDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, desktopProjectOrganizationFile)
	if existing, err := readFileUTF8(path); err == nil {
		var header struct {
			Version int `json:"version"`
		}
		if json.Unmarshal(existing, &header) == nil && header.Version > desktopProjectOrganizationVersion {
			// tl2670 fail-open：跳过重写（v2 字节原样保留），WARN 按路径去重
			// 一次，返回 nil 让调用方继续——拒写会沿 registerTopic 链把新
			// topic 挡在侧边栏索引外（#155）。分组是增强，会话显示是核心。
			noteProjectOrganizationNewerVersion(path, header.Version)
			return nil
		}
	}
	b, err := json.MarshalIndent(organizationFromProjectsFile(f), "", "  ")
	if err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, b, 0o644)
}

// tl2670: 降级告知面。版本不识别属用户可见的状态变化（分组回退基础模式），
// 但探测点在无 App/无 tab 的存盘路径里，故经包级 notifier 钩子（App 启动时
// 注册，headless/测试进程保持 nil——降级照常执行，只省 toast）走到 Wails
// runtime 事件通道，前端转一次性 info toast。与 ask:background 提醒同族
// （runtime UI hint，不进 per-tab reducer），与 takeoverPromptSink 同款
// 包级钩子注册法。
const projectOrgVersionDegradedEvent = "app:project-org-degraded"

var (
	projectOrgVersionMu       sync.Mutex
	projectOrgVersionWarned   = map[string]bool{}
	projectOrgVersionNoticed  bool
	projectOrgVersionNotifier func()
)

// SetProjectOrganizationVersionDegradedNotifier installs the App-owned emitter
// for the one-shot "newer organization data" notice. Call once at startup; a
// nil notifier keeps the degrade log-only (headless/test processes).
func SetProjectOrganizationVersionDegradedNotifier(fn func()) {
	projectOrgVersionMu.Lock()
	projectOrgVersionNotifier = fn
	projectOrgVersionMu.Unlock()
}

// noteProjectOrganizationNewerVersion records one unrecognized-version hit:
// the WARN is deduped per file path (repeat saves must not spam the log), and
// the user notice fires at most once per process regardless of how many
// distinct paths degrade.
func noteProjectOrganizationNewerVersion(path string, version int) {
	projectOrgVersionMu.Lock()
	firstWarn := !projectOrgVersionWarned[path]
	projectOrgVersionWarned[path] = true
	fireNotice := firstWarn && !projectOrgVersionNoticed && projectOrgVersionNotifier != nil
	if fireNotice {
		projectOrgVersionNoticed = true
	}
	notify := projectOrgVersionNotifier
	projectOrgVersionMu.Unlock()
	if firstWarn {
		slog.Warn("desktop: project organization file version is newer than supported; keeping it untouched and running without its groups",
			"path", path, "version", version, "supported", desktopProjectOrganizationVersion)
	}
	if fireNotice && notify != nil {
		notify()
	}
}

package topic

// 迁移自根（tl2013 波1，topic 注册写口唯二收点 tl1208）；分层归属=域服务。宿主回调（projects 文件读写/路径规整）经 topic_hooks.go 注入，main init 恒装。

// topic 注册的写口唯二收点（tl1208，1197 方案获批件第二要素）。
//
// desktop-projects.json 里 topic 注册列表（GlobalTopics / Projects[].Topics /
// 各自 PinnedTopics / DeletedTopics 墓碑 / 分组成员）的全部**成员变更**只从
// 两个收点过：
//
//	RegisterTopic   —— 登记/更新（新增、复活墓碑、批量补登、置顶翻转）；
//	                   tl1262 起 project 登记同事务收敛 global 侧注册
//	                   （唯一归属写侧落地，遗留重复判 project 的既有裁决）
//	UnregisterTopic —— 注销（删除清扫、空壳清理；墓碑可选题）
//
// 既有散布写口（新建会话补登 / fork 补登 / 迁移批量补登 / deleteTopic /
// 空壳清理 / 置顶翻转 / 手动排序）全部改为经由收点；收点在改完权威文件后
// 同步 internal/topicregistry 唯一归属索引（写后即同步，读侧直查不悬空）。
//
// 纪律（源码守卫钉死，见 topic_registry_write_guard_test.go）：
//   - 本文件之外的生产代码零处直接变更 topic 注册列表；
//   - loadProjectsFile/normalizeProjectsFile/applyProjectOrganization 的
//     列表赋值属于「加载视图构建」（去重/顺序投影，不新增成员），守卫按
//     函数名豁免；
//   - ReorderTopicOrder 是保序重排（completeTopicOrder 输入输出同集合的
//     置换），不改归属成员，守卫按置换性质单独验证。
//
// 锁序：收点内部持有 desktopProjectsFileMu（updateProjectsFile）做磁盘
// 变更；索引同步发生在磁盘锁释放之后（SyncFromSource 自带包级锁 + 一次
// os.Stat + 一次 JSON 解析，持磁盘锁期间无索引侧磁盘 IO）。

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/topicregistry"
)

// TopicRegistryCacheFile 是唯一归属索引的持久化缓存（派生数据，可随时
// 丢弃重建；format 版本门见 internal/topicregistry）。
const TopicRegistryCacheFile = "topic-registry.json"

var (
	topicRegistryConfigMu      sync.Mutex
	topicRegistryConfiguredDir string
)

// ensureTopicRegistryConfigured 把唯一索引接到权威源。目录变更时重配
// （测试换临时目录的隔离路径），配置本身廉价（两次路径拼接 + 赋值）。
func ensureTopicRegistryConfigured() {
	dir := tabcore.DesktopConfigDir()
	topicRegistryConfigMu.Lock()
	defer topicRegistryConfigMu.Unlock()
	if topicRegistryConfiguredDir == dir {
		return
	}
	topicregistry.Configure(
		filepath.Join(dir, TopicRegistryCacheFile),
		filepath.Join(dir, tabcore.DesktopProjectsFile),
		func() topicregistry.SourceView { return topicRegistrySourceView(callLoadProjectsFile()) },
	)
	topicRegistryConfiguredDir = dir
}

// topicRegistrySourceView 把 loadProjectsFile 的结果投影成索引重建源。
// root 已由 loadProjectsFile 规整为绝对路径，索引侧只做 Clean 归一。
func topicRegistrySourceView(f tabcore.DesktopProjectFile) topicregistry.SourceView {
	view := topicregistry.SourceView{
		Global:       f.GlobalTopics,
		GlobalPinned: f.GlobalPinnedTopics,
		Deleted:      make(map[string]bool, len(f.DeletedTopics)),
	}
	for _, id := range f.DeletedTopics {
		view.Deleted[id] = true
	}
	for _, p := range f.Projects {
		view.Projects = append(view.Projects, topicregistry.ProjectTopics{
			Root:   p.Root,
			Topics: p.Topics,
			Pinned: p.PinnedTopics,
		})
	}
	return view
}

// Warmup 是启动期预热面（重建先于直查的 boot 时序）：在会话
// 目录列表/侧栏/壳对账的首次直查之前完成索引构建。失败不阻断启动——
// OwnerOf/Snapshot 的 ensureFresh 兜底会在首查时就地重建。
func Warmup() {
	ensureTopicRegistryConfigured()
	_ = topicregistry.SyncFromSource()
}

// SyncRegistryIndex 在收点完成磁盘变更后同步唯一归属索引。
// 失败只告警不回滚：索引是派生数据，下次 stamp 过期会自动重建
// （重建先于直查由 OwnerOf/Snapshot 的 ensureFresh 保证）。
func SyncRegistryIndex() {
	ensureTopicRegistryConfigured()
	if err := topicregistry.SyncFromSource(); err != nil {
		slog.Warn("desktop: topic registry index sync failed", "err", err)
	}
}

// OwnerOf 是读侧直查入口：topicId 的唯一归属行。
// 未配置（headless 冷机）/索引未建时返回 miss，读侧回落既有启发式。
func OwnerOf(topicID string) (topicregistry.Entry, bool) {
	ensureTopicRegistryConfigured()
	return topicregistry.OwnerOf(topicID)
}

// TopicRegisterOpts 是 RegisterTopic 的行为开关。
type TopicRegisterOpts struct {
	// respectTombstones=true：批量补登/修复扫描语义——已在 DeletedTopics
	// 墓碑里的 id 不复活（扫描绝不能复活用户删除的话题）。
	RespectTombstones bool
	// ensureProject=true：project scope 且项目不存在时补建项目条目
	// （新建会话/隔离 fork 场景是唯一合法的建项目时机）。
	EnsureProject bool
	// pinUpdate=true：置顶翻转模式——在位更新置顶态，不前置插入、不改
	// 成员集合；发现逻辑（哪些 scope 持有该 topic）在磁盘锁内按既有
	// SetTopicPinned 语义执行（含标题表探测）。
	PinUpdate bool
	// pinned 在 pinUpdate 模式下是置顶目标态。
	Pinned bool
}

// TopicUnregisterOpts 是 UnregisterTopic 的行为开关。
type TopicUnregisterOpts struct {
	// tombstone=true：摘除的同时写墓碑（deleteTopic 语义——防止并发
	// 修复扫描复活）。false：仅摘除（空壳清理语义，历史上不写墓碑）。
	Tombstone bool
	// onlyScope 非 nil：只从该 scope 摘除（空壳清理的历史语义——只清
	// 自己 scope 的注册，不动其它 scope）。nil：全 scope 清扫。
	OnlyScope *TopicScopeRef
}

// TopicScopeRef 标识一个注册 scope（global 的 root 为空串）。
type TopicScopeRef struct {
	Scope string
	Root  string
}

// RegisterTopic 是 topic 注册的收点之一：登记/更新。
//
// 默认（前置插入模式）保持既有单话题 prepend 语义：清墓碑（显式登记
// 复活）、置顶插入（新话题在侧栏顶）；批量 id 一次落盘（迁移路径）。
// pinUpdate 模式在位翻转置顶态。
func RegisterTopic(scope, workspaceRoot string, opt TopicRegisterOpts, topicIDs ...string) error {
	scope = strings.TrimSpace(scope)
	if scope == "global" {
		workspaceRoot = ""
	} else if scope == "project" {
		workspaceRoot = callNormalizeProjectRoot(workspaceRoot)
		if workspaceRoot == "" {
			return fmt.Errorf("workspaceRoot is required for project scope")
		}
	} else {
		return fmt.Errorf("unsupported scope %q", scope)
	}
	ids := make([]string, 0, len(topicIDs))
	for _, id := range topicIDs {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	if opt.PinUpdate {
		if len(ids) != 1 {
			return fmt.Errorf("pin update takes exactly one topicID, got %d", len(ids))
		}
	}
	ids = tabcore.UniqueStrings(ids)
	if len(ids) == 0 {
		return nil
	}

	var err error
	if opt.PinUpdate {
		err = callUpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
			return registerTopicPinMutator(f, workspaceRoot, ids[0], opt.Pinned)
		})
	} else {
		err = callUpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
			return registerTopicPrependMutator(f, workspaceRoot, ids, opt)
		})
	}
	if err != nil {
		return err
	}
	SyncRegistryIndex()
	return nil
}

// registerTopicPrependMutator 原 prependTopicsInProjectsFileOpts 的变更体
// （语义逐行保留）：墓碑在磁盘锁内核验/清除，防删除与扫描写竞争复活。
func registerTopicPrependMutator(f *tabcore.DesktopProjectFile, workspaceRoot string, topicIDs []string, opt TopicRegisterOpts) (bool, error) {
	live := topicIDs
	changed := false
	if opt.RespectTombstones {
		live = make([]string, 0, len(topicIDs))
		for _, id := range topicIDs {
			if !tabcore.ContainsDesktopString(f.DeletedTopics, id) {
				live = append(live, id)
			}
		}
		if len(live) == 0 {
			return false, nil
		}
	} else {
		for _, id := range topicIDs {
			if next := tabcore.RemoveString(f.DeletedTopics, id); !slices.Equal(next, f.DeletedTopics) {
				f.DeletedTopics = next
				changed = true
			}
		}
	}
	if workspaceRoot == "" {
		// tl1283: global 登记的写口拦截（唯一归属判 project 的另一半落地）。
		// 已被任一项目注册的 topic 不得再落 globalTopics——tab 修复链路
		// （ensureTopicIndexed 按 tab.Scope 补登）、会话 meta 驱动的重钉
		// （restoreSessionTopicIndex 按 meta.Scope 补登）、心跳 global 任务
		// 绑定等项目归属会话等生成面此前都会直灌 global 侧，Global 区复发
		// 列出项目会话（tl1262 收敛后同日复发即此形态）。拦截是静默跳过：
		// topic 已在其归属位置可见，调用方的「让话题出现在侧栏」目标已满足，
		// 报错反而触发重试循环。与 tl1262 对称：project 登记清 global 侧，
		// global 登记不落项目侧、也不剥项目归属。
		live = filterGlobalRegistrationByProjectOwnership(f, live)
		if len(live) == 0 {
			return changed, nil
		}
		next := tabcore.UniqueStrings(append(append([]string(nil), live...), f.GlobalTopics...))
		if slices.Equal(next, f.GlobalTopics) {
			return changed, nil
		}
		f.GlobalTopics = next
		return true, nil
	}
	// tl1262: project 登记收敛 global 侧注册（同事务、同收点）。注册层此前
	// 只加不删：一个已在 globalTopics 的 topic 被登记进项目（754 打开链路的
	// 绑定 scope 纠正、自动化按项目根补登等）后就同时挂在两个 scope 的注册
	// 列表里——desktop-projects.json 侧 Global 区与项目区各渲染一行（用户
	// 实测双截图），catalog 投影同题双行（SyncMetadata 原样喂两份）。归属
	// 裁决规则沿用注册唯一索引重建的既有语义（遗留重复判 project，
	// registryShellRefs 同款），把裁决落到写口，让持久真相源自己收敛。
	globalConverged := convergeGlobalRegistration(f, live)
	// tl2180: stale roots resolve through the durable relocation map BEFORE
	// matching, so a chain that still carries the old root registers under
	// the project's current identity instead of resurrecting a duplicate.
	workspaceRoot = f.ResolveRelocatedRoot(workspaceRoot)
	for i, p := range f.Projects {
		if !callSameProjectRoot(p.Root, workspaceRoot) {
			continue
		}
		// tl2180: unique ownership also holds project↔project (the tl1262
		// ruling already converges the global side). Strip lands only here —
		// with the owner entry present — so a registration can never orphan a
		// topic by stripping its only holder before creating the owner.
		crossConverged := convergeCrossProjectRegistration(f, workspaceRoot, live)
		next := tabcore.UniqueStrings(append(append([]string(nil), live...), p.Topics...))
		if slices.Equal(next, p.Topics) {
			// 项目侧已登记也可能仍需收敛 global/跨项目侧残留（既有双注册
			// 存量），不能提前返回 false 吞掉收敛写。
			return changed || globalConverged || crossConverged, nil
		}
		f.Projects[i].Topics = next
		return true, nil
	}
	if !opt.EnsureProject {
		// Owner entry absent and this chain does not create projects: leave
		// every existing holder untouched (stripping here would orphan the
		// topics with nobody to hold them).
		return changed || globalConverged, nil
	}
	// Defensive: the loop above already checked every project with
	// sameProjectRoot, so this is normally unreachable. It stays as a second
	// guard because the append is the only place a new root enters the file.
	if callProjectRootExists(f, workspaceRoot) {
		crossConverged := convergeCrossProjectRegistration(f, workspaceRoot, live)
		return changed || globalConverged || crossConverged, nil
	}
	// The append below is already a durable write, so the strip's result does
	// not need to influence changed — call it for its side effect only.
	_ = convergeCrossProjectRegistration(f, workspaceRoot, live)
	f.Projects = append(f.Projects, tabcore.DesktopProject{Root: workspaceRoot, Topics: live})
	return true, nil
}

// convergeCrossProjectRegistration removes the given topic ids from every
// project entry other than ownerRoot (topics list, pinned list, group
// members). It is the tl2180 project↔project half of the unique-ownership
// write contract: a topic id belongs to exactly one project (one transcript,
// one project dir), so a registration under ownerRoot must not leave the same
// id listed under another project — the incident's double-attachment where
// the relocated project and its resurrected duplicate both rendered the same
// topic. The owner's own entry is untouched, and tombstones are not consulted
// here (the respectTombstones pre-pass already filtered live ids; stripping a
// tombstoned id from a stale holder is the same convergence the global side
// performs).
func convergeCrossProjectRegistration(f *tabcore.DesktopProjectFile, ownerRoot string, topicIDs []string) bool {
	if len(topicIDs) == 0 || len(f.Projects) == 0 {
		return false
	}
	changed := false
	for i := range f.Projects {
		p := &f.Projects[i]
		if callSameProjectRoot(p.Root, ownerRoot) {
			continue
		}
		for _, topicID := range topicIDs {
			if next := tabcore.RemoveString(p.Topics, topicID); !slices.Equal(next, p.Topics) {
				p.Topics = next
				changed = true
			}
			if next := tabcore.RemoveString(p.PinnedTopics, topicID); !slices.Equal(next, p.PinnedTopics) {
				p.PinnedTopics = next
				changed = true
			}
			if next, removed := callGroupsWithoutTopic(p.Groups, topicID); removed {
				p.Groups = next
				p.GroupsRevision++
				changed = true
			}
		}
	}
	return changed
}

// convergeGlobalRegistration removes the given topic ids from every global
// registration surface (topics list, pinned list, group members). It is the
// tl1262 half of the unique-ownership write contract: registering a topic
// under a project makes the project its only registration scope. The reverse
// direction is deliberately untouched — a global registration never strips a
// project owner (heartbeat/自动化登记不得抢走项目归属；project wins 已经是
// 注册唯一索引重建与 registryShellRefs 的既有裁决). Tombstoned ids are not
// stripped here: respectTombstones callers never put them into `live`, and
// stripping them would be a second, unrequested mutation.
func convergeGlobalRegistration(f *tabcore.DesktopProjectFile, topicIDs []string) bool {
	changed := false
	for _, topicID := range topicIDs {
		if next := tabcore.RemoveString(f.GlobalTopics, topicID); !slices.Equal(next, f.GlobalTopics) {
			f.GlobalTopics = next
			changed = true
		}
		if next := tabcore.RemoveString(f.GlobalPinnedTopics, topicID); !slices.Equal(next, f.GlobalPinnedTopics) {
			f.GlobalPinnedTopics = next
			changed = true
		}
		if next, removed := callGroupsWithoutTopic(f.GlobalGroups, topicID); removed {
			f.GlobalGroups = next
			f.GlobalGroupsRevision++
			changed = true
		}
	}
	return changed
}

// filterGlobalRegistrationByProjectOwnership drops topic ids that are already
// registered under any project's sidebar list, so a global-scope registration
// cannot pull them into GlobalTopics. It is the tl1283 half of the
// unique-ownership write contract: the project is the only registration scope,
// and an automation repair writing the global side (tab repair re-indexing by
// tab.Scope, restoreSessionTopicIndex re-pinning by meta.Scope) must not
// resurrect the Global-section duplicate after a tl1262-style convergence.
// Tombstoned ids were already removed from the incoming list by the
// respectTombstones pre-pass, and project-held ids that are ALSO tombstoned
// cannot happen (RegisterTopic's project branch clears the tombstone it
// revives), so no tombstone interaction here. Read from the live in-lock file,
// not the derived ownership index: the mutator runs under
// desktopProjectsFileMu, so this sees the exact state the write lands on.
func filterGlobalRegistrationByProjectOwnership(f *tabcore.DesktopProjectFile, topicIDs []string) []string {
	if len(topicIDs) == 0 || len(f.Projects) == 0 {
		return topicIDs
	}
	filtered := make([]string, 0, len(topicIDs))
	for _, topicID := range topicIDs {
		held := false
		for _, p := range f.Projects {
			if tabcore.ContainsDesktopString(p.Topics, topicID) || tabcore.ContainsDesktopString(p.PinnedTopics, topicID) {
				held = true
				break
			}
		}
		if !held {
			filtered = append(filtered, topicID)
		}
	}
	return filtered
}

// registerTopicPinMutator 原 SetTopicPinned 变更体（语义逐行保留）：
// 发现逻辑（标题表或注册列表持有该 topic 的第一个 scope）在磁盘锁内。
func registerTopicPinMutator(f *tabcore.DesktopProjectFile, workspaceRoot, topicID string, pinned bool) (bool, error) {
	for i, p := range f.Projects {
		m := LoadTopicTitles(p.Root)
		if _, ok := m[topicID]; !ok && !tabcore.ContainsDesktopString(p.Topics, topicID) {
			continue
		}
		next := tabcore.RemoveString(f.Projects[i].PinnedTopics, topicID)
		if pinned {
			next = tabcore.PrependUniqueString(f.Projects[i].PinnedTopics, topicID)
		}
		if slices.Equal(next, f.Projects[i].PinnedTopics) {
			return false, nil
		}
		f.Projects[i].PinnedTopics = next
		return true, nil
	}
	globalTitles := LoadTopicTitles("")
	if _, ok := globalTitles[topicID]; !ok && !tabcore.ContainsDesktopString(f.GlobalTopics, topicID) {
		return false, fmt.Errorf("topic %q not found", topicID)
	}
	next := tabcore.RemoveString(f.GlobalPinnedTopics, topicID)
	if pinned {
		next = tabcore.PrependUniqueString(f.GlobalPinnedTopics, topicID)
	}
	if slices.Equal(next, f.GlobalPinnedTopics) {
		return false, nil
	}
	f.GlobalPinnedTopics = next
	return true, nil
}

// UnregisterTopic 是 topic 注册的收点之二：注销。
// 默认全 scope 清扫（注册列表/置顶/分组成员）+ 墓碑（可关）。
func UnregisterTopic(topicID string, opt TopicUnregisterOpts) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return nil
	}
	err := callUpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		return unregisterTopicMutator(f, topicID, opt)
	})
	if err != nil {
		return err
	}
	SyncRegistryIndex()
	return nil
}

// unregisterTopicMutator 原 RemoveTopicFromProjectsFile 变更体的超集：
// onlyScope 把清扫范围收到一个 scope（空壳清理的历史语义）。
func unregisterTopicMutator(f *tabcore.DesktopProjectFile, topicID string, opt TopicUnregisterOpts) (bool, error) {
	inScope := func(scope string, root string) bool {
		if opt.OnlyScope == nil {
			return true
		}
		if opt.OnlyScope.Scope != scope {
			return false
		}
		return scope == "global" || callSameProjectRoot(opt.OnlyScope.Root, root)
	}
	changed := false
	if inScope("global", "") {
		if next := tabcore.RemoveString(f.GlobalTopics, topicID); !slices.Equal(next, f.GlobalTopics) {
			f.GlobalTopics = next
			changed = true
		}
		if next := tabcore.RemoveString(f.GlobalPinnedTopics, topicID); !slices.Equal(next, f.GlobalPinnedTopics) {
			f.GlobalPinnedTopics = next
			changed = true
		}
		if next, removed := callGroupsWithoutTopic(f.GlobalGroups, topicID); removed {
			f.GlobalGroups = next
			f.GlobalGroupsRevision++
			changed = true
		}
	}
	if opt.Tombstone {
		if next := tabcore.PrependUniqueString(f.DeletedTopics, topicID); !slices.Equal(next, f.DeletedTopics) {
			f.DeletedTopics = next
			changed = true
		}
	}
	for i, p := range f.Projects {
		if !inScope("project", p.Root) {
			continue
		}
		if next := tabcore.RemoveString(p.Topics, topicID); !slices.Equal(next, p.Topics) {
			f.Projects[i].Topics = next
			changed = true
		}
		if next := tabcore.RemoveString(p.PinnedTopics, topicID); !slices.Equal(next, p.PinnedTopics) {
			f.Projects[i].PinnedTopics = next
			changed = true
		}
		if next, removed := callGroupsWithoutTopic(p.Groups, topicID); removed {
			f.Projects[i].Groups = next
			f.Projects[i].GroupsRevision++
			changed = true
		}
	}
	return changed, nil
}

// ReorderTopicOrder 是保序重排的收口（原 ReorderTopics 变更体，语义逐行
// 保留）：completeTopicOrder 保证输出是输入集合的置换（缺项补尾、未知/
// 重复即拒），归属成员不变。守卫按置换性质单独验证该豁免。
func ReorderTopicOrder(scope, workspaceRoot string, orderedTopicIDs []string) error {
	return callUpdateProjectsFile(func(f *tabcore.DesktopProjectFile) (bool, error) {
		if scope == "global" {
			next, orderErr := callCompleteTopicOrder(orderedTopicIDs, f.GlobalTopics)
			if orderErr != nil {
				return false, orderErr
			}
			changed := !slices.Equal(next, f.GlobalTopics) || !f.GlobalManualTopicOrder
			f.GlobalTopics, f.GlobalManualTopicOrder = next, true
			return changed, nil
		}
		i := callProjectIndexByRoot(f.Projects, workspaceRoot)
		if i < 0 {
			return false, callUnregisteredProjectError(workspaceRoot)
		}
		next, orderErr := callCompleteTopicOrder(orderedTopicIDs, f.Projects[i].Topics)
		if orderErr != nil {
			return false, orderErr
		}
		changed := !slices.Equal(next, f.Projects[i].Topics) || !f.Projects[i].ManualTopicOrder
		f.Projects[i].Topics, f.Projects[i].ManualTopicOrder = next, true
		return changed, nil
	})
}

// --- Deprecated 转发垫片：仅供既有测试沿用旧名。生产代码一律直呼收点，
// 新增调用守卫会拦（topic_registry_write_guard_test.go）。 -------------

// PrependTopicInProjectsFile forwards to RegisterTopic (deprecated shim).
//
// Deprecated: 生产代码改用 RegisterTopic；垫片仅为既有测试保留。
func PrependTopicInProjectsFile(workspaceRoot, topicID string, ensureProject bool) error {
	// 单话题前置是显式登记（话题创建/活跃 tab 补登/回收站恢复）：清墓碑，
	// 让话题完整回归而不是半状态回归（原注释语义，由漏斗默认路径承接）。
	scope := "global"
	if strings.TrimSpace(workspaceRoot) != "" {
		scope = "project"
	}
	return RegisterTopic(scope, workspaceRoot, TopicRegisterOpts{EnsureProject: ensureProject}, topicID)
}

// PrependTopicsInProjectsFile forwards to RegisterTopic (deprecated shim).
//
// Deprecated: 生产代码改用 RegisterTopic（批量 + respectTombstones）；
// 垫片仅为既有测试保留。
func PrependTopicsInProjectsFile(workspaceRoot string, topicIDs []string, ensureProject bool) error {
	scope := "global"
	if strings.TrimSpace(workspaceRoot) != "" {
		scope = "project"
	}
	return RegisterTopic(scope, workspaceRoot, TopicRegisterOpts{RespectTombstones: true, EnsureProject: ensureProject}, topicIDs...)
}

// RemoveTopicFromProjectsFile forwards to UnregisterTopic (deprecated shim).
//
// Deprecated: 生产代码改用 UnregisterTopic；垫片仅为既有测试保留。
func RemoveTopicFromProjectsFile(topicID string) error {
	return UnregisterTopic(topicID, TopicUnregisterOpts{Tombstone: true})
}

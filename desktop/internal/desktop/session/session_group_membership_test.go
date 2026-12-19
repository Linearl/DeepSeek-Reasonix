package session

// session_group_membership_test.go — tl2358 红绿对偶（破坏即红）。
//
// 核心场景（任务书必测矩阵第 1 行）：版本 0 无组，仅给标题提交 x，第一次保存前
// 另一个写入者建了同名异 ID 的组（team-17/研发组/[keep]），版本升 1，第一次保存
// 返回未应用。修复前的行为在冲突重读时把按标题查找偷偷换成按上轮生成的临时 ID
// 查找（collab-研发组），于是无视刚出现的同名组再建一个重复组 —— 「原错误生成
// ID 再利用时必红」。修复后的行为每轮都按原始输入查找：第二轮按标题命中
// team-17，把 x 并入既有组，两读两写、提交版本依次 0、1。
//
// 既有 fakeManageSessionsHost 的 saveConflicts 只改返回值、不改变下一次读到的
// 快照，不能当并发写入者；groupRetryHost2358 在保存评估前真实注入组并推进版本，
// 并深拷贝每次保存请求、盯守 spare-capacity 哨兵（共享底层数组被原地 append
// 覆写即 corrupt）。冲突场景属并发类，同路径 ×3（任务书矩阵「三入口各连续 3 次」）。

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
)

// saveRequest2358 记录一次版本化保存请求的深拷贝（请求到达即拷，之后调用方再
// 改候选切片不影响断言）。
type saveRequest2358 struct {
	expectedRevision uint64
	groups           []tabcore.DesktopGroup
}

// groupRetryHost2358 embeds fakeManageSessionsHost and overrides the two
// roster CAS methods: reads can fail per script, saves can fail per script,
// a scripted concurrent writer commits a group before a chosen save is
// evaluated, and every save request is deep-copied for assertions.
type groupRetryHost2358 struct {
	fakeManageSessionsHost

	mu       sync.Mutex
	groups   []tabcore.DesktopGroup
	revision uint64

	// inject：第 N 次（1 起）保存评估前并发写入者落库的组；版本 +1，保存按
	// 「未应用」返回 —— 模拟真冲突（下一次读到的快照已变）。
	inject map[int]tabcore.DesktopGroup
	// conflictAll：每次保存都冲突（并发写入者只推进版本不改组）。
	conflictAll bool
	// saveErrAt / readErrAt：第 N 次保存/读取强制返回的真实错误。
	saveErrAt map[int]error
	readErrAt map[int]error
	// sentinels：组 ID → 应留在 TopicIDs[len]（容量内）的哨兵；读路径发现被
	// 覆写即置 corrupt —— 共享底层数组被原地 append 污染的探针。
	sentinels map[string]string
	corrupt   bool

	reads    int
	writes   int
	saveReqs []saveRequest2358
}

func (h *groupRetryHost2358) GetProjectGroups(scope, workspaceRoot string) (ProjectGroupsSnapshot, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reads++
	if err, ok := h.readErrAt[h.reads]; ok {
		return ProjectGroupsSnapshot{}, err
	}
	for _, group := range h.groups {
		sentinel, tracked := h.sentinels[group.ID]
		if !tracked || len(group.TopicIDs) >= cap(group.TopicIDs) {
			continue
		}
		spare := group.TopicIDs[len(group.TopicIDs):cap(group.TopicIDs)]
		if spare[0] != sentinel {
			h.corrupt = true
		}
	}
	return ProjectGroupsSnapshot{Groups: append([]tabcore.DesktopGroup(nil), h.groups...), Revision: h.revision}, nil
}

func (h *groupRetryHost2358) SaveSessionGroupsVersioned(scope, workspaceRoot string, expectedRevision uint64, groups []tabcore.DesktopGroup) (ProjectGroupsSnapshot, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writes++
	h.saveReqs = append(h.saveReqs, saveRequest2358{expectedRevision: expectedRevision, groups: deepCopyGroups2358(groups)})
	if err, ok := h.saveErrAt[h.writes]; ok {
		return ProjectGroupsSnapshot{}, err
	}
	if h.conflictAll {
		// 另一个写入者推进了版本、内容按其为准（此处等价于组不变）。
		h.revision = expectedRevision + 1
		return ProjectGroupsSnapshot{Groups: append([]tabcore.DesktopGroup(nil), h.groups...), Revision: h.revision}, nil
	}
	if injected, ok := h.inject[h.writes]; ok {
		h.groups = append(append([]tabcore.DesktopGroup(nil), h.groups...), deepCopyGroups2358([]tabcore.DesktopGroup{injected})...)
		h.revision++
		return ProjectGroupsSnapshot{Groups: append([]tabcore.DesktopGroup(nil), h.groups...), Revision: h.revision}, nil
	}
	h.groups = deepCopyGroups2358(groups)
	h.revision = expectedRevision + 1
	return ProjectGroupsSnapshot{Groups: deepCopyGroups2358(h.groups), Revision: h.revision, Applied: true}, nil
}

func deepCopyGroups2358(groups []tabcore.DesktopGroup) []tabcore.DesktopGroup {
	out := make([]tabcore.DesktopGroup, len(groups))
	for i, group := range groups {
		out[i] = group
		out[i].TopicIDs = append([]string(nil), group.TopicIDs...)
	}
	return out
}

// groupWithSpareSentinel2358 builds a group whose TopicIDs keeps a sentinel in
// the spare capacity beyond len: an in-place append over the shared backing
// array clobbers it, a copied backing array leaves it alone.
func groupWithSpareSentinel2358(id, title, member, sentinel string) tabcore.DesktopGroup {
	backing := make([]string, 0, 4)
	backing = append(backing, member, sentinel)
	return tabcore.DesktopGroup{ID: id, Title: title, TopicIDs: backing[:1]}
}

func sameIDs2358(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// 必测矩阵第 1 行（加入路径）：仅标题提交 x，首个保存前并发写入者建了
// team-17/研发组/[keep]。期望：两读两写、提交版本依次 0、1、最终唯一该组含
// keep、x、无信号。旧缺陷（重读沿用临时 ID）会建出第二个同名组 —— 必红。
func TestGroupRetry2358AddByTitleFilesExistingSameNameGroup(t *testing.T) {
	for round := 1; round <= 3; round++ {
		host := &groupRetryHost2358{
			inject: map[int]tabcore.DesktopGroup{1: {ID: "team-17", Title: "研发组", TopicIDs: []string{"keep"}}},
		}
		if err := AddTopicToGroup(host, "global", "", "x", "", "研发组"); err != nil {
			t.Fatalf("round %d: AddTopicToGroup: %v", round, err)
		}
		host.mu.Lock()
		defer host.mu.Unlock()
		if host.reads != 2 || host.writes != 2 {
			t.Fatalf("round %d: reads=%d writes=%d, want exactly 2 reads / 2 writes (conflict then retry by title)", round, host.reads, host.writes)
		}
		if len(host.saveReqs) != 2 || host.saveReqs[0].expectedRevision != 0 || host.saveReqs[1].expectedRevision != 1 {
			t.Fatalf("round %d: save revisions = %d requests, want expected revisions 0 then 1", round, len(host.saveReqs))
		}
		titled := 0
		for _, group := range host.groups {
			if group.Title != "研发组" {
				continue
			}
			titled++
			if group.ID != "team-17" {
				t.Fatalf("round %d: filed into group %q, want the concurrently created team-17 (a second same-name group means the stale generated id won)", round, group.ID)
			}
			if !sameIDs2358(group.TopicIDs, []string{"keep", "x"}) {
				t.Fatalf("round %d: team-17 members = %v, want [keep x]", round, group.TopicIDs)
			}
		}
		if titled != 1 {
			t.Fatalf("round %d: %d groups titled 研发组, want exactly one", round, titled)
		}
		if host.corrupt {
			t.Fatalf("round %d: shared backing array was mutated in place", round)
		}
		if _, _, emits, _ := host.snapshot(); emits != 0 {
			t.Fatalf("round %d: emits=%d, want none during retries", round, emits)
		}
	}
}

// 必测矩阵第 2 行（容量哨兵）：被追加的目标组 TopicIDs 有剩余容量且容量内带
// 哨兵，冲突重读后哨兵必须原样 —— 追加前复制底层数组，不能只复制外层。原地
// append 会把哨兵覆写成 x，重读探针当场置 corrupt（红证形态），并在第二轮把
// 已并入的 x 当成新成员再次追加。
func TestGroupRetry2358SpareCapacitySentinelSurvivesConflictReread(t *testing.T) {
	for round := 1; round <= 3; round++ {
		host := &groupRetryHost2358{
			groups:    []tabcore.DesktopGroup{groupWithSpareSentinel2358("grp-cap", "研发组", "keep", "SENTINEL")},
			sentinels: map[string]string{"grp-cap": "SENTINEL"},
			inject:    map[int]tabcore.DesktopGroup{1: {ID: "team-17", Title: "研发组", TopicIDs: []string{"keep"}}},
		}
		if err := AddTopicToGroup(host, "global", "", "x", "", "研发组"); err != nil {
			t.Fatalf("round %d: AddTopicToGroup: %v", round, err)
		}
		host.mu.Lock()
		defer host.mu.Unlock()
		if host.corrupt {
			t.Fatalf("round %d: in-place append clobbered the spare-capacity sentinel of the pre-save snapshot", round)
		}
		if host.writes != 2 {
			t.Fatalf("round %d: writes=%d, want the conflict-retry pair", round, host.writes)
		}
		for _, group := range host.groups {
			switch group.ID {
			case "grp-cap":
				if !sameIDs2358(group.TopicIDs, []string{"keep", "x"}) {
					t.Fatalf("round %d: filed group members = %v, want [keep x]", round, group.TopicIDs)
				}
			case "team-17":
				if !sameIDs2358(group.TopicIDs, []string{"keep"}) {
					t.Fatalf("round %d: concurrent writer group members = %v, want untouched [keep]", round, group.TopicIDs)
				}
			default:
				t.Fatalf("round %d: unexpected group %#v in roster", round, group)
			}
		}
	}
}

// 必测矩阵第 2 行（钉住旧行为，红阶段即须绿）：并存同名组时明确 ID 胜出、仅
// 标题按原顺序匹配首个。
func TestGroupRetry2358ExplicitIDWinsAndTitleMatchesInOrder(t *testing.T) {
	newHost := func() *groupRetryHost2358 {
		return &groupRetryHost2358{groups: []tabcore.DesktopGroup{
			{ID: "g1", Title: "Team", TopicIDs: []string{"a"}},
			{ID: "g2", Title: "Team", TopicIDs: []string{"b"}},
		}}
	}
	byID := newHost()
	if err := AddTopicToGroup(byID, "global", "", "t9", "g2", "Team"); err != nil {
		t.Fatalf("AddTopicToGroup(by id): %v", err)
	}
	byID.mu.Lock()
	if byID.writes != 1 || !sameIDs2358(byID.groups[1].TopicIDs, []string{"b", "t9"}) || !sameIDs2358(byID.groups[0].TopicIDs, []string{"a"}) {
		byID.mu.Unlock()
		t.Fatalf("explicit id filed into the wrong group: %#v", byID.groups)
	}
	byID.mu.Unlock()

	byTitle := newHost()
	if err := AddTopicToGroup(byTitle, "global", "", "t9", "", "Team"); err != nil {
		t.Fatalf("AddTopicToGroup(by title): %v", err)
	}
	byTitle.mu.Lock()
	defer byTitle.mu.Unlock()
	if byTitle.writes != 1 || !sameIDs2358(byTitle.groups[0].TopicIDs, []string{"a", "t9"}) || !sameIDs2358(byTitle.groups[1].TopicIDs, []string{"b"}) {
		t.Fatalf("title filing did not match the first same-title group in order: %#v", byTitle.groups)
	}
}

// 必测矩阵第 2 行（钉住旧行为）：加入空目标直接成功且零读写；已归属同组零写；
// 空 topic 报错。
func TestGroupRetry2358AddEmptyTargetSkipsAndAlreadyFiledWritesNothing(t *testing.T) {
	host := &groupRetryHost2358{groups: []tabcore.DesktopGroup{{ID: "g1", Title: "Team", TopicIDs: []string{"x"}}}}
	if err := AddTopicToGroup(host, "global", "", "x", " ", "  "); err != nil {
		t.Fatalf("empty targets: %v, want a silent success", err)
	}
	host.mu.Lock()
	if host.reads != 0 || host.writes != 0 {
		host.mu.Unlock()
		t.Fatalf("empty targets touched the roster: reads=%d writes=%d", host.reads, host.writes)
	}
	host.mu.Unlock()

	if err := AddTopicToGroup(host, "global", "", "x", "", "Team"); err != nil {
		t.Fatalf("already filed: %v", err)
	}
	host.mu.Lock()
	if host.writes != 0 {
		wrote := host.writes
		host.mu.Unlock()
		t.Fatalf("already-filed add wrote %d times, want zero", wrote)
	}
	host.mu.Unlock()

	if err := AddTopicToGroup(host, "global", "", "  ", "", "Team"); err == nil || !strings.Contains(err.Error(), "topicId is required") {
		t.Fatalf("empty topic error = %v, want topicId is required", err)
	}
}

// 必测矩阵第 5 行（加入路径份额）：五次冲突原样报并发失败，第六次保存不可达，
// roster 不动、无信号。并发类 ×3。
func TestGroupRetry2358AddExhaustsFiveConflicts(t *testing.T) {
	for round := 1; round <= 3; round++ {
		host := &groupRetryHost2358{conflictAll: true}
		err := AddTopicToGroup(host, "global", "", "x", "", "研发组")
		if err == nil || !strings.Contains(err.Error(), "config changed concurrently, retry") || !strings.Contains(err.Error(), "研发组") {
			t.Fatalf("round %d: error = %v, want the concurrent-change retry error naming the target", round, err)
		}
		host.mu.Lock()
		defer host.mu.Unlock()
		if host.reads != 5 || host.writes != 5 {
			t.Fatalf("round %d: reads=%d writes=%d, want the loop bounded at 5 attempts", round, host.reads, host.writes)
		}
		if len(host.groups) != 0 {
			t.Fatalf("round %d: groups = %#v, want an untouched roster", round, host.groups)
		}
	}
}

// 必测矩阵第 4 行（加入路径份额）：真实保存错误立即返回，不重试、不落库。
func TestGroupRetry2358AddSaveErrorStopsTheLoop(t *testing.T) {
	boom := errors.New("disk boom")
	host := &groupRetryHost2358{saveErrAt: map[int]error{1: boom}}
	if err := AddTopicToGroup(host, "global", "", "x", "", "研发组"); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want the save error itself", err)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.writes != 1 || len(host.groups) != 0 {
		t.Fatalf("writes=%d groups=%#v, want a single failed save and an untouched roster", host.writes, host.groups)
	}
}

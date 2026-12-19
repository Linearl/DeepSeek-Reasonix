package session

// session_group_membership_move_batch_test.go — tl2358 A2 红绿对偶：单移与批移
// 迁入唯一 CAS 循环后的冲突语义与逐行必测矩阵。
//
// 红证（A2 阶段，与加入路径同款缺陷）：仅标题提交、首个保存前并发写入者建同名
// 异 ID 组，旧实现在冲突重读沿用上轮生成的临时 ID 再建重复组；批移另带原地
// append 覆写 spare-capacity 哨兵的缺陷。并发类场景同路径 ×3。

import (
	"errors"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
)

// 必测矩阵第 1 行（单移）：仅标题移动 m，首个保存前并发写入者建了
// team-17/研发组/[keep]。旧缺陷在冲突重读沿用临时 ID 再建重复组 —— 必红。
func TestGroupRetry2358MoveByTitleFilesExistingSameNameGroup(t *testing.T) {
	for round := 1; round <= 3; round++ {
		host := &groupRetryHost2358{
			inject: map[int]tabcore.DesktopGroup{1: {ID: "team-17", Title: "研发组", TopicIDs: []string{"keep"}}},
		}
		group, removed, already, err := MoveTopicToGroup(host, "global", "", "m", "", "研发组")
		if err != nil {
			t.Fatalf("round %d: MoveTopicToGroup: %v", round, err)
		}
		if removed == nil || len(removed) != 0 || already {
			t.Fatalf("round %d: removed=%v already=%v, want empty removals and a real move", round, removed, already)
		}
		if group.ID != "team-17" || group.Title != "研发组" {
			t.Fatalf("round %d: filed into group %q/%q, want the concurrently created team-17", round, group.ID, group.Title)
		}
		host.mu.Lock()
		defer host.mu.Unlock()
		if host.reads != 2 || host.writes != 2 {
			t.Fatalf("round %d: reads=%d writes=%d, want the conflict-retry pair", round, host.reads, host.writes)
		}
		if len(host.saveReqs) != 2 || host.saveReqs[0].expectedRevision != 0 || host.saveReqs[1].expectedRevision != 1 {
			t.Fatalf("round %d: save revisions, want 0 then 1", round)
		}
		titled := 0
		for _, g := range host.groups {
			if g.Title != "研发组" {
				continue
			}
			titled++
			if !sameIDs2358(g.TopicIDs, []string{"keep", "m"}) {
				t.Fatalf("round %d: members = %v, want [keep m] in team-17", round, g.TopicIDs)
			}
		}
		if titled != 1 {
			t.Fatalf("round %d: %d groups titled 研发组, want exactly one (a duplicate means the stale generated id won)", round, titled)
		}
		if host.corrupt {
			t.Fatalf("round %d: shared backing array was mutated in place", round)
		}
		if _, _, emits, _ := host.snapshot(); emits != 0 {
			t.Fatalf("round %d: emits=%d, want none during retries", round, emits)
		}
	}
}

// 必测矩阵第 1 行（批移）：仅标题批量移动 y。旧缺陷同款 —— 必红。
func TestGroupRetry2358BatchByTitleFilesExistingSameNameGroup(t *testing.T) {
	for round := 1; round <= 3; round++ {
		host := &groupRetryHost2358{
			inject: map[int]tabcore.DesktopGroup{1: {ID: "team-17", Title: "研发组", TopicIDs: []string{"keep"}}},
		}
		outcome, err := BatchMoveToGroup(host, "global", "", []string{"y"}, "", "研发组")
		if err != nil {
			t.Fatalf("round %d: BatchMoveToGroup: %v", round, err)
		}
		if len(outcome.Items) != 1 || !outcome.Items[0].OK || outcome.Items[0].AlreadyFiled {
			t.Fatalf("round %d: item = %#v, want a real move", round, outcome.Items)
		}
		if outcome.Group.ID != "team-17" {
			t.Fatalf("round %d: filed into group %q, want the concurrently created team-17", round, outcome.Group.ID)
		}
		host.mu.Lock()
		defer host.mu.Unlock()
		if host.reads != 2 || host.writes != 2 {
			t.Fatalf("round %d: reads=%d writes=%d, want the conflict-retry pair", round, host.reads, host.writes)
		}
		if len(host.saveReqs) != 2 || host.saveReqs[0].expectedRevision != 0 || host.saveReqs[1].expectedRevision != 1 {
			t.Fatalf("round %d: save revisions, want 0 then 1", round)
		}
		titled := 0
		for _, g := range host.groups {
			if g.Title != "研发组" {
				continue
			}
			titled++
			if !sameIDs2358(g.TopicIDs, []string{"keep", "y"}) {
				t.Fatalf("round %d: members = %v, want [keep y] in team-17", round, g.TopicIDs)
			}
		}
		if titled != 1 {
			t.Fatalf("round %d: %d groups titled 研发组, want exactly one (a duplicate means the stale generated id won)", round, titled)
		}
		if host.corrupt {
			t.Fatalf("round %d: shared backing array was mutated in place", round)
		}
		if _, _, emits, _ := host.snapshot(); emits != 0 {
			t.Fatalf("round %d: emits=%d, want none during retries", round, emits)
		}
	}
}

// 必测矩阵第 2 行（批移份额，容量哨兵）：目标组带 spare-capacity 哨兵。旧实现
// 原地 append 覆写哨兵，且冲突重读后把已并入成员当新成员 —— 必红。
func TestGroupRetry2358BatchSpareCapacitySentinelSurvivesConflictReread(t *testing.T) {
	for round := 1; round <= 3; round++ {
		host := &groupRetryHost2358{
			groups:    []tabcore.DesktopGroup{groupWithSpareSentinel2358("grp-cap", "研发组", "keep", "SENTINEL")},
			sentinels: map[string]string{"grp-cap": "SENTINEL"},
			inject:    map[int]tabcore.DesktopGroup{1: {ID: "team-17", Title: "研发组", TopicIDs: []string{"keep"}}},
		}
		outcome, err := BatchMoveToGroup(host, "global", "", []string{"y"}, "", "研发组")
		if err != nil {
			t.Fatalf("round %d: BatchMoveToGroup: %v", round, err)
		}
		if outcome.Group.ID != "grp-cap" {
			t.Fatalf("round %d: filed into %q, want the first same-title group grp-cap", round, outcome.Group.ID)
		}
		host.mu.Lock()
		defer host.mu.Unlock()
		if host.corrupt {
			t.Fatalf("round %d: in-place append clobbered the spare-capacity sentinel of the pre-save snapshot", round)
		}
		if host.writes != 2 {
			t.Fatalf("round %d: writes=%d, want the conflict-retry pair", round, host.writes)
		}
		for _, g := range host.groups {
			switch g.ID {
			case "grp-cap":
				if !sameIDs2358(g.TopicIDs, []string{"keep", "y"}) {
					t.Fatalf("round %d: filed group members = %v, want [keep y]", round, g.TopicIDs)
				}
			case "team-17":
				if !sameIDs2358(g.TopicIDs, []string{"keep"}) {
					t.Fatalf("round %d: concurrent writer group members = %v, want untouched [keep]", round, g.TopicIDs)
				}
			default:
				t.Fatalf("round %d: unexpected group %#v in roster", round, g)
			}
		}
	}
}

// 必测矩阵第 2 行（钉住旧行为，红阶段即须绿）：并存同名组时单移/批移的明确 ID
// 胜出；仅标题按原顺序匹配首个。
func TestGroupRetry2358MoveAndBatchExplicitIDWinsAndTitleMatchesInOrder(t *testing.T) {
	newHost := func() *groupRetryHost2358 {
		return &groupRetryHost2358{groups: []tabcore.DesktopGroup{
			{ID: "g1", Title: "Team", TopicIDs: []string{"a"}},
			{ID: "g2", Title: "Team", TopicIDs: []string{"b"}},
		}}
	}
	moveByID := newHost()
	group, _, _, err := MoveTopicToGroup(moveByID, "global", "", "t9", "g2", "Team")
	if err != nil || group.ID != "g2" {
		t.Fatalf("move by id: group=%#v err=%v, want g2", group, err)
	}
	moveByID.mu.Lock()
	if moveByID.writes != 1 || !sameIDs2358(moveByID.groups[1].TopicIDs, []string{"b", "t9"}) || !sameIDs2358(moveByID.groups[0].TopicIDs, []string{"a"}) {
		moveByID.mu.Unlock()
		t.Fatalf("move by id filed into the wrong group: %#v", moveByID.groups)
	}
	moveByID.mu.Unlock()

	batchByID := newHost()
	outcome, err := BatchMoveToGroup(batchByID, "global", "", []string{"t9"}, "g2", "Team")
	if err != nil || outcome.Group.ID != "g2" {
		t.Fatalf("batch by id: outcome=%#v err=%v, want g2", outcome, err)
	}
	batchByID.mu.Lock()
	if batchByID.writes != 1 || !sameIDs2358(batchByID.groups[1].TopicIDs, []string{"b", "t9"}) {
		batchByID.mu.Unlock()
		t.Fatalf("batch by id filed into the wrong group: %#v", batchByID.groups)
	}
	batchByID.mu.Unlock()

	moveByTitle := newHost()
	group, _, _, err = MoveTopicToGroup(moveByTitle, "global", "", "t9", "", "Team")
	if err != nil || group.ID != "g1" {
		t.Fatalf("move by title: group=%#v err=%v, want the first same-title group g1", group, err)
	}
	batchByTitle := newHost()
	outcome, err = BatchMoveToGroup(batchByTitle, "global", "", []string{"t9"}, "", "Team")
	if err != nil || outcome.Group.ID != "g1" {
		t.Fatalf("batch by title: outcome=%#v err=%v, want the first same-title group g1", outcome, err)
	}
}

// 必测矩阵第 2/6 行（钉住旧行为）：单移空目标报错零读写；已唯一归属的单移
// removed=nil 零写；批移全已归属零写。
func TestGroupRetry2358MoveBatchNoChangeWritesNothing(t *testing.T) {
	host := &groupRetryHost2358{groups: []tabcore.DesktopGroup{{ID: "g1", Title: "Team", TopicIDs: []string{"x"}}}}
	if _, _, _, err := MoveTopicToGroup(host, "global", "", "x", " ", " "); err == nil || !strings.Contains(err.Error(), "group or groupId is required") {
		t.Fatalf("move with empty targets: err=%v, want group or groupId is required", err)
	}
	host.mu.Lock()
	if host.reads != 0 || host.writes != 0 {
		host.mu.Unlock()
		t.Fatalf("move with empty targets touched the roster: reads=%d writes=%d", host.reads, host.writes)
	}
	host.mu.Unlock()

	group, removed, already, err := MoveTopicToGroup(host, "global", "", "x", "", "Team")
	if err != nil || group.ID != "g1" || !already || removed != nil {
		t.Fatalf("already-only move: group=%#v removed=%v already=%v err=%v, want g1/nil/true/no error", group, removed, already, err)
	}
	batch, err := BatchMoveToGroup(host, "global", "", []string{"x"}, "", "Team")
	if err != nil || len(batch.Items) != 1 || !batch.Items[0].AlreadyFiled || !batch.Items[0].OK {
		t.Fatalf("already-only batch: outcome=%#v err=%v, want alreadyFiled", batch, err)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.writes != 0 {
		t.Fatalf("no-change paths wrote %d times, want zero", host.writes)
	}
}

// 必测矩阵第 3 行（钉住旧行为）：同时在目标及旧组的历史脏输入 —— 单移
// already=true 且有移出记录；批移该项 AlreadyFiled=false；清干净后无变化的
// 单移 removed=nil。
func TestGroupRetry2358DirtyMembershipMoveAndBatch(t *testing.T) {
	host := &groupRetryHost2358{groups: []tabcore.DesktopGroup{
		{ID: "grp-target", Title: "Team", TopicIDs: []string{"x"}},
		{ID: "grp-old", Title: "Old", TopicIDs: []string{"x"}},
	}}
	group, removed, already, err := MoveTopicToGroup(host, "global", "", "x", "grp-target", "")
	if err != nil {
		t.Fatalf("dirty move: %v", err)
	}
	if !already || !sameIDs2358(removed, []string{"Old"}) {
		t.Fatalf("dirty move: already=%v removed=%v, want true and [Old]", already, removed)
	}
	host.mu.Lock()
	if host.writes != 1 || !sameIDs2358(host.groups[0].TopicIDs, []string{"x"}) || len(host.groups[1].TopicIDs) != 0 {
		roster := append([]tabcore.DesktopGroup(nil), host.groups...)
		host.mu.Unlock()
		t.Fatalf("dirty move roster = %#v, want topic only in the target group after one write", roster)
	}
	host.mu.Unlock()

	group, removed, already, err = MoveTopicToGroup(host, "global", "", "x", "grp-target", "")
	if err != nil || group.ID != "grp-target" || !already || removed != nil {
		t.Fatalf("clean second move: group=%#v removed=%v already=%v err=%v, want nil removals", group, removed, already, err)
	}

	batchHost := &groupRetryHost2358{groups: []tabcore.DesktopGroup{
		{ID: "grp-target", Title: "Team", TopicIDs: []string{"x"}},
		{ID: "grp-old", Title: "Old", TopicIDs: []string{"x"}},
	}}
	outcome, err := BatchMoveToGroup(batchHost, "global", "", []string{"x"}, "grp-target", "")
	if err != nil {
		t.Fatalf("dirty batch: %v", err)
	}
	if len(outcome.Items) != 1 || outcome.Items[0].AlreadyFiled {
		t.Fatalf("dirty batch item = %#v, want AlreadyFiled=false (it was pulled out of Old)", outcome.Items)
	}
	batchHost.mu.Lock()
	defer batchHost.mu.Unlock()
	if batchHost.writes != 1 || len(batchHost.groups[1].TopicIDs) != 0 {
		t.Fatalf("dirty batch roster = %#v, want one write and Old emptied", batchHost.groups)
	}
}

// 必测矩阵第 4 行（钉住旧行为）：真实保存错误交还【本轮】removed/already 与
// 本轮项标志；不得返回上一轮结果。冲突一轮后写入者再注入一个含同成员的旧组，
// 第二轮的移出记录必须比第一轮多一条。并发类场景 ×3。
func TestGroupRetry2358SaveErrorReturnsCurrentAttempt(t *testing.T) {
	for round := 1; round <= 3; round++ {
		boom := errors.New("disk boom")
		moveHost := &groupRetryHost2358{
			groups:    []tabcore.DesktopGroup{{ID: "old-a", Title: "OldA", TopicIDs: []string{"m"}}},
			inject:    map[int]tabcore.DesktopGroup{1: {ID: "old-b", Title: "OldB", TopicIDs: []string{"m"}}},
			saveErrAt: map[int]error{2: boom},
		}
		_, removed, already, err := MoveTopicToGroup(moveHost, "global", "", "m", "", "新组")
		if !errors.Is(err, boom) {
			t.Fatalf("round %d: move error = %v, want the save error itself", round, err)
		}
		if already || !sameIDs2358(removed, []string{"OldA", "OldB"}) {
			t.Fatalf("round %d: removed=%v already=%v, want THIS round's [OldA OldB] and false", round, removed, already)
		}
		moveHost.mu.Lock()
		if moveHost.writes != 2 || moveHost.reads != 2 {
			moveHost.mu.Unlock()
			t.Fatalf("round %d: move reads/writes = %d/%d, want conflict then the failed save", round, moveHost.reads, moveHost.writes)
		}
		moveHost.mu.Unlock()

		batchHost := &groupRetryHost2358{
			groups:    []tabcore.DesktopGroup{{ID: "old-a", Title: "OldA", TopicIDs: []string{"m"}}},
			inject:    map[int]tabcore.DesktopGroup{1: {ID: "old-b", Title: "OldB", TopicIDs: []string{"m"}}},
			saveErrAt: map[int]error{2: boom},
		}
		outcome, err := BatchMoveToGroup(batchHost, "global", "", []string{"m"}, "", "新组")
		if !errors.Is(err, boom) {
			t.Fatalf("round %d: batch error = %v, want the save error itself", round, err)
		}
		if len(outcome.Items) != 1 || !outcome.Items[0].OK || outcome.Items[0].AlreadyFiled {
			t.Fatalf("round %d: batch item = %#v, want THIS round's flags (ok, not already)", round, outcome.Items)
		}
		if outcome.Group.ID != "" {
			t.Fatalf("round %d: batch group = %#v, want zero on a failed save", round, outcome.Group)
		}
		batchHost.mu.Lock()
		defer batchHost.mu.Unlock()
		if batchHost.writes != 2 {
			t.Fatalf("round %d: batch writes = %d, want conflict then the failed save", round, batchHost.writes)
		}
	}
}

// 必测矩阵第 5 行（钉住旧行为）：冲突后读错与五次冲突 —— 错误不吞，第六次
// 保存不可达；单移清空输出，批移仅留有序 ID。并发类场景 ×3。
func TestGroupRetry2358ConflictThenReadErrorAndExhaustion(t *testing.T) {
	boom := errors.New("read boom")
	for round := 1; round <= 3; round++ {
		moveHost := &groupRetryHost2358{
			inject:    map[int]tabcore.DesktopGroup{1: {ID: "team-17", Title: "研发组", TopicIDs: []string{"keep"}}},
			readErrAt: map[int]error{2: boom},
		}
		group, removed, already, err := MoveTopicToGroup(moveHost, "global", "", "m", "", "研发组")
		if !errors.Is(err, boom) || group.ID != "" || removed != nil || already {
			t.Fatalf("round %d: move after conflict+read error = (%#v, %v, %v, %v), want zeroed output and the read error", round, group, removed, already, err)
		}
		moveHost.mu.Lock()
		if moveHost.reads != 2 || moveHost.writes != 1 {
			moveHost.mu.Unlock()
			t.Fatalf("round %d: move reads/writes = %d/%d, want one conflict then the failed read", round, moveHost.reads, moveHost.writes)
		}
		moveHost.mu.Unlock()

		batchHost := &groupRetryHost2358{
			inject:    map[int]tabcore.DesktopGroup{1: {ID: "team-17", Title: "研发组", TopicIDs: []string{"keep"}}},
			readErrAt: map[int]error{2: boom},
		}
		outcome, err := BatchMoveToGroup(batchHost, "global", "", []string{"y"}, "", "研发组")
		if !errors.Is(err, boom) || len(outcome.Items) != 1 || outcome.Items[0].TopicID != "y" || outcome.Items[0].OK || outcome.Group.ID != "" {
			t.Fatalf("round %d: batch after conflict+read error = (%#v, %v), want the bare ordered id and the read error", round, outcome, err)
		}

		exhaustMove := &groupRetryHost2358{conflictAll: true}
		group, removed, already, err = MoveTopicToGroup(exhaustMove, "global", "", "m", "", "研发组")
		if err == nil || !strings.Contains(err.Error(), "config changed concurrently, retry") || group.ID != "" || removed != nil || already {
			t.Fatalf("round %d: exhausted move = (%#v, %v, %v, %v), want the concurrent retry error with zeroed output", round, group, removed, already, err)
		}
		exhaustMove.mu.Lock()
		if exhaustMove.writes != 5 || len(exhaustMove.saveReqs) != 5 {
			exhaustMove.mu.Unlock()
			t.Fatalf("round %d: exhausted move writes = %d/%d, want the loop bounded at 5", round, exhaustMove.writes, len(exhaustMove.saveReqs))
		}
		exhaustMove.mu.Unlock()

		exhaustBatch := &groupRetryHost2358{conflictAll: true}
		outcome, err = BatchMoveToGroup(exhaustBatch, "global", "", []string{"y"}, "", "研发组")
		if err == nil || !strings.Contains(err.Error(), "config changed concurrently, retry") || len(outcome.Items) != 1 || outcome.Items[0].TopicID != "y" || outcome.Items[0].OK || outcome.Group.ID != "" {
			t.Fatalf("round %d: exhausted batch = (%#v, %v), want bare ordered id and the concurrent retry error", round, outcome, err)
		}
		exhaustBatch.mu.Lock()
		defer exhaustBatch.mu.Unlock()
		if exhaustBatch.writes != 5 || len(exhaustBatch.saveReqs) != 5 {
			t.Fatalf("round %d: exhausted batch writes = %d/%d, want the sixth save unreachable", round, exhaustBatch.writes, len(exhaustBatch.saveReqs))
		}
	}
}

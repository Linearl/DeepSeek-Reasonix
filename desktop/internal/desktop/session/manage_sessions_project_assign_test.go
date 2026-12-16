package session

// tl2293（包158）：项目分组归属写入 organization 的域测试。归属此前只在
// 前端 localStorage（tl2266 根因：Projects[].ProjectGroup 无非空写入者，
// manifest/tabs 带键全空、GC 分组树不显示）。本文件钉住：
//   - 归属写进 projects 文件（UpdateProjectsFile 通道，任务 911 形态）；
//   - 未知根 / 未知组拒绝且不写；空 groupID=取消分组；
//   - 幂等重写不落盘、不发事件、不留日志；
//   - list payload 带归属映射（前端单一读源）；
//   - 归属写留操作日志但 rollback 明确拒绝（before/after 是归属映射不是
//     catalog 快照，回滚语义不成立——拒绝是诚实的答案）。

import (
	"encoding/json"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
)

// projectAssignFakeHost wraps the shared fake with a stateful projects file
// so the assignment mutator actually persists across Load/Update rounds —
// the shared fakeManageSessionsHost.UpdateProjectsFile applies into a throwaway
// empty file.
type projectAssignFakeHost struct {
	fakeManageSessionsHost
	file tabcore.DesktopProjectFile
}

func (f *projectAssignFakeHost) LoadProjectsFile() tabcore.DesktopProjectFile {
	return f.file
}

func (f *projectAssignFakeHost) UpdateProjectsFile(mutator func(*tabcore.DesktopProjectFile) (bool, error)) error {
	changed, err := mutator(&f.file)
	if err != nil {
		return err
	}
	if changed {
		f.writes++
	}
	return nil
}

func newAssignHost() *projectAssignFakeHost {
	host := &projectAssignFakeHost{}
	host.file = tabcore.DesktopProjectFile{
		Projects: []tabcore.DesktopProject{
			{Root: `C:\work\alpha`, ProjectGroup: ""},
			{Root: `C:\work\beta`, ProjectGroup: ""},
		},
		ProjectGroups: []tabcore.DesktopProjectGroup{
			{ID: "g1", Title: "冷项目"},
			{ID: "g2", Title: "热项目"},
		},
	}
	return host
}

// 破坏即红对偶（任务书）：归组后读 organization 字段仍空 = 红；删同步写
// （前端不调 SetProjectGroup / 本函数不写字段）→ 本用例红。
func TestSetProjectGroupWritesAssignment(t *testing.T) {
	isolateManageSessionsHome(t)
	host := newAssignHost()

	result, err := SetProjectGroup(host, `C:\work\alpha`, "g1")
	if err != nil {
		t.Fatalf("SetProjectGroup: %v", err)
	}
	if !result.Applied {
		t.Fatalf("result = %+v, want applied", result)
	}
	if got := host.file.Projects[0].ProjectGroup; got != "g1" {
		t.Fatalf("Projects[alpha].ProjectGroup = %q, want %q — the assignment never reached the store", got, "g1")
	}
	if _, _, emits, _ := host.snapshot(); emits != 1 {
		t.Fatalf("emits=%d, want the metadata write signal", emits)
	}
}

func TestSetProjectGroupUngroupClears(t *testing.T) {
	isolateManageSessionsHome(t)
	host := newAssignHost()
	host.file.Projects[0].ProjectGroup = "g1"

	if _, err := SetProjectGroup(host, `C:\work\alpha`, ""); err != nil {
		t.Fatalf("SetProjectGroup(ungroup): %v", err)
	}
	if got := host.file.Projects[0].ProjectGroup; got != "" {
		t.Fatalf("Projects[alpha].ProjectGroup = %q, want cleared", got)
	}
}

func TestSetProjectGroupRejectsUnknownRoot(t *testing.T) {
	isolateManageSessionsHome(t)
	host := newAssignHost()

	_, err := SetProjectGroup(host, `C:\work\missing`, "g1")
	if err == nil || !strings.Contains(err.Error(), "no project is registered") {
		t.Fatalf("error = %v, want the unregistered-root refusal", err)
	}
	for i, project := range host.file.Projects {
		if project.ProjectGroup != "" {
			t.Fatalf("Projects[%d].ProjectGroup = %q, want untouched on refusal", i, project.ProjectGroup)
		}
	}
}

func TestSetProjectGroupRejectsUnknownGroup(t *testing.T) {
	isolateManageSessionsHome(t)
	host := newAssignHost()

	_, err := SetProjectGroup(host, `C:\work\alpha`, "ghost")
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("error = %v, want the unknown-group refusal", err)
	}
	if got := host.file.Projects[0].ProjectGroup; got != "" {
		t.Fatalf("Projects[alpha].ProjectGroup = %q, want untouched on refusal", got)
	}
}

// 幂等重写：同值不落盘、不发事件、不留日志——迁移逐条回放时已迁移条目
// 不会制造 N 次 metadata 事件（908 的重拉churn前车之鉴）。
func TestSetProjectGroupNoOpSkipsWriteAndSignal(t *testing.T) {
	isolateManageSessionsHome(t)
	host := newAssignHost()
	host.file.Projects[0].ProjectGroup = "g1"

	result, err := SetProjectGroup(host, `C:\work\alpha`, "g1")
	if err != nil {
		t.Fatalf("SetProjectGroup no-op: %v", err)
	}
	if result.Applied {
		t.Fatalf("no-op reported applied=true, want false with no write")
	}
	if _, _, emits, _ := host.snapshot(); emits != 0 {
		t.Fatalf("emits=%d, want none on a no-op", emits)
	}
}

// 目录引用存 canonical 拼写（大小写不敏感匹配、不存调用方变体）——引用与
// catalog 不因大小写漂移分叉。
func TestSetProjectGroupStoresCanonicalGroupID(t *testing.T) {
	isolateManageSessionsHome(t)
	host := newAssignHost()

	if _, err := SetProjectGroup(host, `c:\WORK\alpha`, "G2"); err != nil {
		t.Fatalf("SetProjectGroup: %v", err)
	}
	if got := host.file.Projects[0].ProjectGroup; got != "g2" {
		t.Fatalf("stored ProjectGroup = %q, want the canonical catalog id %q", got, "g2")
	}
}

// list payload 带归属映射：只有非空条目；取消分组后键消失。
func TestManageSessionsListCarriesProjectAssignments(t *testing.T) {
	isolateManageSessionsHome(t)
	host := newAssignHost()

	if _, err := SetProjectGroup(host, `C:\work\alpha`, "g1"); err != nil {
		t.Fatalf("SetProjectGroup: %v", err)
	}
	list, err := ManageSessionsList(host)
	if err != nil {
		t.Fatalf("ManageSessionsList: %v", err)
	}
	if got := list.ProjectAssignments; len(got) != 1 || got[`C:\work\alpha`] != "g1" {
		t.Fatalf("ProjectAssignments = %v, want only alpha→g1", got)
	}

	if _, err := SetProjectGroup(host, `C:\work\alpha`, ""); err != nil {
		t.Fatalf("SetProjectGroup(ungroup): %v", err)
	}
	list, err = ManageSessionsList(host)
	if err != nil {
		t.Fatalf("ManageSessionsList: %v", err)
	}
	if len(list.ProjectAssignments) != 0 {
		t.Fatalf("ProjectAssignments = %v, want empty after ungroup", list.ProjectAssignments)
	}
}

// 归属写留痕（892 安全约束）但 rollback 明确拒绝：before/after 是归属映射，
// 不是 catalog 快照，"unsupported kind" 是诚实答案而非损坏反序列化。
func TestSetProjectGroupOpLoggedButNotRollbackable(t *testing.T) {
	isolateManageSessionsHome(t)
	host := newAssignHost()

	result, err := SetProjectGroup(host, `C:\work\alpha`, "g1")
	if err != nil {
		t.Fatalf("SetProjectGroup: %v", err)
	}
	if result.OpID == "" {
		t.Fatalf("applied write must carry an op id (留痕)")
	}
	if _, err := RollbackManageOperation(host, result.OpID); err == nil || !strings.Contains(err.Error(), "unsupported kind") {
		t.Fatalf("rollback error = %v, want the unsupported-kind refusal", err)
	}
}

// op 日志的 before/after 快照是归属映射（JSON object），不是 catalog 数组。
func TestSetProjectGroupOpLogSnapshotsAreAssignmentMaps(t *testing.T) {
	isolateManageSessionsHome(t)
	host := newAssignHost()

	result, err := SetProjectGroup(host, `C:\work\alpha`, "g1")
	if err != nil {
		t.Fatalf("SetProjectGroup: %v", err)
	}
	ops, err := readManageSessionsOps()
	if err != nil {
		t.Fatalf("readManageSessionsOps: %v", err)
	}
	var found *ManageSessionsOperation
	for i, op := range ops {
		if op.OpID == result.OpID {
			found = &ops[i]
		}
	}
	if found == nil {
		t.Fatalf("op %s missing from the log", result.OpID)
	}
	var before map[string]string
	if err := json.Unmarshal(found.Before, &before); err != nil {
		t.Fatalf("before snapshot is not an assignment map: %v (raw %s)", err, found.Before)
	}
	if len(before) != 0 {
		t.Fatalf("before = %v, want the empty pre-write map", before)
	}
	var after map[string]string
	if err := json.Unmarshal(found.After, &after); err != nil {
		t.Fatalf("after snapshot is not an assignment map: %v (raw %s)", err, found.After)
	}
	if after[`C:\work\alpha`] != "g1" {
		t.Fatalf("after = %v, want alpha→g1", after)
	}
}

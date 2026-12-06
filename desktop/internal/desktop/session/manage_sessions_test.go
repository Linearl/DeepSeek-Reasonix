package session

// manage_sessions_test.go — 包143 manage 簇二刷 M2 随件（破坏即红）。
//
// 域函数只经 ManageSessionsHost 端口触达宿主：本件用内存假宿主驱动，证明域逻辑对
// App 零隐藏耦合（端口之外拿不到任何宿主能力），并钉迁移面实读到的语义：
//   - roster 的 CAS 重试环（版本冲突重试，五次不中即报错，且不留痕不发信号）；
//   - 写操作必留痕（任务 892 安全约束）：日志写不进去必须作为错误返回，不许吞；
//   - list / op_log 两个读 action 的 JSON 形态（前端契约：空集合序列化为 []）。
// 根包 manage_sessions_test.go 的 18 个端到端用例经壳+适配器+真实宿主覆盖其余行为。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
)

// isolateManageSessionsHome points the operation log's directory
// (REASONIX_HOME) at a fresh temp dir and proves the isolation took effect
// before anything may write.
func isolateManageSessionsHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "reasonix")
	t.Setenv("REASONIX_HOME", home)
	if got := tabcore.DesktopConfigDir(); got != home {
		t.Fatalf("desktop config dir = %q, want the isolated REASONIX_HOME %q — refusing to write elsewhere", got, home)
	}
	return home
}

// fakeManageSessionsHost is an in-memory ManageSessionsHost. The session-group
// roster store is the only stateful part the tests assert on; saveConflicts
// makes that many upcoming versioned saves report "not applied".
type fakeManageSessionsHost struct {
	mu            sync.Mutex
	groups        []tabcore.DesktopGroup
	revision      uint64
	reads         int
	writes        int
	saveConflicts int
	emits         int
}

func (f *fakeManageSessionsHost) GetProjectGroups(scope, workspaceRoot string) (ProjectGroupsSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return ProjectGroupsSnapshot{Groups: append([]tabcore.DesktopGroup(nil), f.groups...), Revision: f.revision}, nil
}

func (f *fakeManageSessionsHost) SaveSessionGroups(scope, workspaceRoot string, groups []tabcore.DesktopGroup) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.groups = append([]tabcore.DesktopGroup(nil), groups...)
	f.revision++
	return nil
}

func (f *fakeManageSessionsHost) SaveSessionGroupsVersioned(scope, workspaceRoot string, expectedRevision uint64, groups []tabcore.DesktopGroup) (ProjectGroupsSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes++
	if f.saveConflicts > 0 {
		f.saveConflicts--
		return ProjectGroupsSnapshot{Groups: append([]tabcore.DesktopGroup(nil), f.groups...), Revision: f.revision + 1}, nil
	}
	f.groups = append([]tabcore.DesktopGroup(nil), groups...)
	f.revision = expectedRevision + 1
	return ProjectGroupsSnapshot{Groups: append([]tabcore.DesktopGroup(nil), f.groups...), Revision: f.revision, Applied: true}, nil
}

func (f *fakeManageSessionsHost) FilterKnownGroupMembers(groups []tabcore.DesktopGroup) []tabcore.DesktopGroup {
	return groups
}

func (f *fakeManageSessionsHost) LoadProjectsFile() tabcore.DesktopProjectFile {
	return tabcore.DesktopProjectFile{}
}

func (f *fakeManageSessionsHost) UpdateProjectsFile(mutator func(*tabcore.DesktopProjectFile) (bool, error)) error {
	_, err := mutator(&tabcore.DesktopProjectFile{})
	return err
}

func (f *fakeManageSessionsHost) EmitManageSessionsWriteChanged() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.emits++
}

func (f *fakeManageSessionsHost) NormalizeOrganizationTarget(scope, workspaceRoot string) (string, string, error) {
	return scope, workspaceRoot, nil
}

func (f *fakeManageSessionsHost) PlanGroupDeletion(groups []tabcore.DesktopGroup, groupID string, cascade bool) (DeleteGroupsPlan, error) {
	return DeleteGroupsPlan{Deleted: []string{groupID}}, nil
}

func (f *fakeManageSessionsHost) ApplyGroupDeletion(groups []tabcore.DesktopGroup, groupID string, cascade bool) ([]tabcore.DesktopGroup, DeleteGroupsPlan, error) {
	return groups, DeleteGroupsPlan{Deleted: []string{groupID}}, nil
}

func (f *fakeManageSessionsHost) ValidateProjectGroups(groups []tabcore.DesktopProjectGroup) error {
	return nil
}

func (f *fakeManageSessionsHost) NonNilGroups(groups []tabcore.DesktopGroup) []tabcore.DesktopGroup {
	return groups
}

func (f *fakeManageSessionsHost) LoadTopicTitles(workspaceRoot string) map[string]string { return nil }

func (f *fakeManageSessionsHost) RenameCollabSession(topicID, sessionPath, title string) (agent.RenameSessionResult, error) {
	return agent.RenameSessionResult{}, nil
}

func (f *fakeManageSessionsHost) MoveCollabTopicToGroup(topicID, sessionPath, scope, workspaceRoot, groupID, groupTitle string) (agent.MoveTopicToGroupResult, error) {
	return agent.MoveTopicToGroupResult{}, nil
}

func (f *fakeManageSessionsHost) TopicTrashSessionPaths(topicID string) ([]string, error) {
	return nil, nil
}

func (f *fakeManageSessionsHost) TopicHasActiveRuntimeWork(topicID string) bool { return false }

func (f *fakeManageSessionsHost) TrashTopic(topicID string) error { return nil }

func (f *fakeManageSessionsHost) snapshot() (reads, writes, emits int, groups []tabcore.DesktopGroup) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads, f.writes, f.emits, append([]tabcore.DesktopGroup(nil), f.groups...)
}

// The port is implemented by the fake and nothing else reaches the domain:
// compile-time proof that the domain needs no capability beyond the port.
var _ ManageSessionsHost = (*fakeManageSessionsHost)(nil)

// An omitted scope resolves to the global roster; a given scope is trimmed
// and passed through.
func TestManageSessionsScopeDefaultsToGlobal(t *testing.T) {
	if got := manageSessionsScope(""); got != "global" {
		t.Fatalf(`manageSessionsScope("") = %q, want "global"`, got)
	}
	if got := manageSessionsScope("  project "); got != "project" {
		t.Fatalf(`manageSessionsScope("  project ") = %q, want "project"`, got)
	}
}

// The roster write is a compare-and-swap loop: a version conflict (the store
// answered "not applied") is retried against a fresh snapshot, and the change
// lands on the retry.
func TestMutateSessionGroupsRetriesOnVersionConflict(t *testing.T) {
	isolateManageSessionsHome(t)
	host := &fakeManageSessionsHost{saveConflicts: 1}

	result, err := CreateSessionGroup(host, "", "", "g1", "Group 1", "")
	if err != nil {
		t.Fatalf("CreateSessionGroup: %v", err)
	}
	if !result.Applied || result.GroupID != "g1" || result.Kind != groupKindSession {
		t.Fatalf("result = %+v, want the created group applied", result)
	}
	reads, writes, emits, groups := host.snapshot()
	if reads != 2 || writes != 2 {
		t.Fatalf("reads=%d writes=%d, want 2 reads / 2 writes (one per CAS attempt)", reads, writes)
	}
	if emits != 1 || len(groups) != 1 || groups[0].ID != "g1" {
		t.Fatalf("emits=%d groups=%v, want one write signal and the group in the roster", emits, groups)
	}
}

// Five conflicts in a row exhaust the loop: the caller gets the retry error,
// and nothing is logged or signalled as a completed write.
func TestMutateSessionGroupsGivesUpAfterFiveConflicts(t *testing.T) {
	isolateManageSessionsHome(t)
	host := &fakeManageSessionsHost{saveConflicts: 100}

	_, err := CreateSessionGroup(host, "", "", "g1", "Group 1", "")
	if err == nil || !strings.Contains(err.Error(), "config changed concurrently, retry") {
		t.Fatalf("CreateSessionGroup error = %v, want the concurrent-change retry error", err)
	}
	reads, writes, emits, groups := host.snapshot()
	if reads != 5 || writes != 5 {
		t.Fatalf("reads=%d writes=%d, want the loop bounded at 5 attempts", reads, writes)
	}
	if emits != 0 || len(groups) != 0 {
		t.Fatalf("emits=%d groups=%v, want no write signal and an untouched roster", emits, groups)
	}
	if _, statErr := os.Stat(filepath.Join(tabcore.DesktopConfigDir(), manageSessionsOpLogName)); !os.IsNotExist(statErr) {
		t.Fatalf("a failed write must not be logged as a mutation (stat err = %v)", statErr)
	}
}

// Every write leaves an operation-log line that names the same op the caller
// got back; a refused write (unknown parent) touches neither the roster, the
// log, nor the tree event.
func TestCreateSessionGroupLogsTheWriteAndRefusesUnknownParent(t *testing.T) {
	home := isolateManageSessionsHome(t)
	host := &fakeManageSessionsHost{}

	result, err := CreateSessionGroup(host, "", "", "g1", "Group 1", "")
	if err != nil {
		t.Fatalf("CreateSessionGroup: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(home, manageSessionsOpLogName))
	if err != nil {
		t.Fatalf("operation log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("operation log has %d lines, want exactly one", len(lines))
	}
	var op ManageSessionsOperation
	if err := json.Unmarshal([]byte(lines[0]), &op); err != nil {
		t.Fatalf("operation log line is not one operation: %v", err)
	}
	if op.OpID == "" || op.OpID != result.OpID {
		t.Fatalf("logged op id %q, want the caller's %q (rollback keys on it)", op.OpID, result.OpID)
	}
	if op.Action != "group_create" || op.Kind != groupKindSession || op.Subject != "g1" || !op.Applied {
		t.Fatalf("logged operation = %+v, want the applied group_create of g1", op)
	}
	if len(op.Before) == 0 || len(op.After) == 0 {
		t.Fatal("logged operation must carry the before/after roster snapshots (the rollback source)")
	}

	unknown := &fakeManageSessionsHost{}
	if _, err := CreateSessionGroup(unknown, "", "", "g2", "Group 2", "no-such-parent"); err == nil || !strings.Contains(err.Error(), "parent group \"no-such-parent\" does not exist") {
		t.Fatalf("unknown parent error = %v, want it naming the missing parent", err)
	}
	if reads, writes, emits, groups := unknown.snapshot(); reads != 1 || writes != 0 || emits != 0 || len(groups) != 0 {
		t.Fatalf("refused write: reads=%d writes=%d emits=%d groups=%v, want one read and nothing else", reads, writes, emits, groups)
	}
}

// 任务 892 安全约束：写操作必留痕。A group that was created but whose log
// line could not be written is reported as created AND failed — never as a
// clean success.
func TestCreateSessionGroupSurfacesOperationLogFailure(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// REASONIX_HOME sits under a regular file: the log directory cannot be created.
	t.Setenv("REASONIX_HOME", filepath.Join(blocked, "reasonix"))
	host := &fakeManageSessionsHost{}

	result, err := CreateSessionGroup(host, "", "", "g1", "Group 1", "")
	if err == nil || !strings.Contains(err.Error(), "group created but operation log failed") {
		t.Fatalf("error = %v, want the created-but-unlogged failure", err)
	}
	if !result.Applied || result.GroupID != "g1" {
		t.Fatalf("result = %+v, want the group reported applied alongside the log failure", result)
	}
	if _, _, emits, groups := host.snapshot(); emits != 1 || len(groups) != 1 {
		t.Fatalf("emits=%d groups=%v, want the roster write and its signal to have happened", emits, groups)
	}
}

// list and op_log are the two read actions: their payloads must serialize the
// empty collections as [] / {} so the panel never has to null-check, and the
// global roster key is always present (an empty roster is still a roster).
func TestManageSessionsReadActionsSerializeEmptyCollections(t *testing.T) {
	isolateManageSessionsHome(t)
	host := &fakeManageSessionsHost{}

	raw, err := ManageSessions(host, "list", nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if want := `{"groups":{"global":[]},"projectGroups":[],"sessions":[]}`; string(raw) != want {
		t.Fatalf("list payload = %s, want %s", raw, want)
	}

	raw, err = ManageSessions(host, "op_log", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("op_log: %v", err)
	}
	if want := `{"operations":[]}`; string(raw) != want {
		t.Fatalf("op_log payload = %s, want %s", raw, want)
	}
}

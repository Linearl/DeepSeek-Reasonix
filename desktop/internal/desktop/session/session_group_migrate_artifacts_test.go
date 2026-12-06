package session

// session_group_migrate_artifacts_test.go — 包143 manage 簇二刷 M4 随件（破坏即红）。
//
// 根包 session_group_migrate_test.go / session_topic_migrate_test.go 已端到端钉住
// 「迁移失败 → 磁盘回到迁移前」（半迁移态为红）；本件把同一纪律钉到迁入域包的
// 文件搬移/回滚日志本体上，不经过 App、分组名册与注册表：
//   ① 一次搬家 = 转录 + 全部 stem 前缀侧车（含目录形态），非前缀文件不动，.meta
//      身份改写为目标分区；
//   ② 目标撞车即拒绝且不覆盖既有目标；此前已搬的名字都登记在日志里；
//   ③ 回滚 = 日志逆向搬回 + .meta 身份还原 + 每条记录两侧目录的会话索引失效
//      （经包内既有的会话路径键钩子）；
//   ④ AppendUniqueDir：空值跳过、去首尾空白、大小写不敏感去重、保序。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/store"
)

// artifactFamily lists the files one artifactFixture session owns, relative to
// its directory, in the order the move visits them (names are sorted). The
// images member is a directory (image packs move whole).
var artifactFamily = []string{
	".events.jsonl",
	".images" + string(filepath.Separator) + "p.png",
	".jsonl",
	".jsonl.meta",
}

// artifactFixture writes one session family into dir with the given identity,
// plus one non-family neighbour ("-twin": no dot right after the stem) that
// must never be touched. Returns the transcript path.
func artifactFixture(t *testing.T, dir, id, scope, workspaceRoot string) string {
	t.Helper()
	sessionPath := filepath.Join(dir, id+store.SessionTranscriptSuffix)
	for _, name := range []string{id + ".images" + string(filepath.Separator) + "p.png", id + "-twin.jsonl"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", name, err)
		}
	}
	for name, body := range map[string]string{
		id + ".jsonl":        "transcript\n",
		id + ".events.jsonl": "events\n",
		id + ".images" + string(filepath.Separator) + "p.png": "png\n",
		id + "-twin.jsonl": "not a family member\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	stamp := time.Now().UTC()
	meta := agent.BranchMeta{
		ID:            id,
		Scope:         scope,
		WorkspaceRoot: workspaceRoot,
		TopicID:       "topic-" + id,
		TopicTitle:    "T-" + id,
		CreatedAt:     stamp,
		UpdatedAt:     stamp,
	}
	if err := agent.SaveBranchMeta(sessionPath, meta); err != nil {
		t.Fatalf("write meta: %v", err)
	}
	return sessionPath
}

// assertFamilyLocation checks that every family member is present in `have`
// and absent in `want` (moved out).
func assertFamilyLocation(t *testing.T, id, have, want string) {
	t.Helper()
	assertMembersLocation(t, id, artifactFamily, have, want)
}

// assertMembersLocation is assertFamilyLocation for the named id+suffix
// members only.
func assertMembersLocation(t *testing.T, id string, suffixes []string, have, want string) {
	t.Helper()
	for _, suffix := range suffixes {
		if _, err := os.Stat(filepath.Join(have, id+suffix)); err != nil {
			t.Errorf("%s not found in %s (%v)", id+suffix, have, err)
		}
		if _, err := os.Lstat(filepath.Join(want, id+suffix)); !os.IsNotExist(err) {
			t.Errorf("%s still in %s (err=%v)", id+suffix, want, err)
		}
	}
}

func readMetaIdentity(t *testing.T, sessionPath string) (scope, workspaceRoot string) {
	t.Helper()
	meta, ok, err := agent.LoadBranchMeta(sessionPath)
	if err != nil || !ok {
		t.Fatalf("load meta %s: ok=%v err=%v", sessionPath, ok, err)
	}
	return meta.Scope, meta.WorkspaceRoot
}

func TestMigrateSessionArtifactsMovesWholeFamilyAndRewritesMeta(t *testing.T) {
	base := t.TempDir()
	src, dst := filepath.Join(base, "src"), filepath.Join(base, "dst")
	targetRoot := filepath.Join(base, "project")
	id := "20261111-090000-a"
	sessionPath := artifactFixture(t, src, id, "global", "")
	journal := &GroupMigrationJournal{}

	got, err := MigrateSessionArtifacts(src, dst, sessionPath, "project", targetRoot, journal)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if want := filepath.Join(dst, id+".jsonl"); got != want {
		t.Fatalf("new transcript path = %q, want %q", got, want)
	}
	assertFamilyLocation(t, id, dst, src)

	// The non-family neighbour is not stem-prefixed: it stays put, untouched.
	twin, err := os.ReadFile(filepath.Join(src, id+"-twin.jsonl"))
	if err != nil || string(twin) != "not a family member\n" {
		t.Fatalf("non-family neighbour moved or clobbered (err=%v data=%q)", err, string(twin))
	}

	// Identity rewritten to the target partition.
	scope, workspaceRoot := readMetaIdentity(t, got)
	if scope != "project" || workspaceRoot != targetRoot {
		t.Fatalf("meta identity after move = (%q, %q), want (project, %q)", scope, workspaceRoot, targetRoot)
	}

	// One journal entry per moved name; only the .meta entry carries the
	// pre-move snapshot the rollback restores from.
	if len(journal.entries) != len(artifactFamily) {
		t.Fatalf("journal has %d entries, want %d (one per moved name)", len(journal.entries), len(artifactFamily))
	}
	withSnapshot := 0
	for _, entry := range journal.entries {
		if !filepath.IsAbs(entry.from) || !filepath.IsAbs(entry.to) {
			t.Fatalf("journal entry paths are not absolute: %+v", entry)
		}
		if entry.hasMeta {
			withSnapshot++
			if !strings.HasSuffix(entry.from, store.SessionMetaFileSuffix) {
				t.Fatalf("snapshot carried by a non-meta entry: %+v", entry)
			}
		}
	}
	if withSnapshot != 1 {
		t.Fatalf("%d journal entries carry a meta snapshot, want exactly 1", withSnapshot)
	}
}

func TestMigrateSessionArtifactsRefusesExistingTargetAndRollsBackEarlierMoves(t *testing.T) {
	base := t.TempDir()
	src, dst := filepath.Join(base, "src"), filepath.Join(base, "dst")
	id := "20261111-090100-b"
	sessionPath := artifactFixture(t, src, id, "global", "")

	// Names move in sorted order (.events < .images < .jsonl < .jsonl.meta): a
	// pre-existing target for the last name fails the move after three names
	// are already gone — the mid-move state only the journal can undo.
	obstacle := filepath.Join(dst, id+store.SessionMetaFileSuffix)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatalf("mkdir dst: %v", err)
	}
	if err := os.WriteFile(obstacle, []byte("obstacle\n"), 0o644); err != nil {
		t.Fatalf("plant obstacle: %v", err)
	}
	journal := &GroupMigrationJournal{}
	if _, err := MigrateSessionArtifacts(src, dst, sessionPath, "project", filepath.Join(base, "project"), journal); err == nil || !strings.Contains(err.Error(), "target already exists") {
		t.Fatalf("move into an occupied target: err = %v, want a target-exists refusal", err)
	}
	if len(journal.entries) != len(artifactFamily)-1 {
		t.Fatalf("journal has %d entries after the refusal, want %d (every completed move)", len(journal.entries), len(artifactFamily)-1)
	}
	if data, err := os.ReadFile(obstacle); err != nil || string(data) != "obstacle\n" {
		t.Fatalf("the pre-existing target was overwritten (err=%v data=%q)", err, string(data))
	}

	journal.Rollback()

	// Only the journaled moves come back. The refused name never moved: its
	// source copy is still in place (the journal does not know about it) and
	// its pre-existing target is untouched — the source directory is whole
	// again, exactly what the root transaction relies on after its rollback.
	moved, refused := artifactFamily[:len(artifactFamily)-1], artifactFamily[len(artifactFamily)-1]
	assertMembersLocation(t, id, moved, src, dst)
	for _, dir := range []string{src, dst} {
		if _, err := os.Stat(filepath.Join(dir, id+refused)); err != nil {
			t.Errorf("the refused name %s is missing from %s (%v)", id+refused, dir, err)
		}
	}
	if data, err := os.ReadFile(obstacle); err != nil || string(data) != "obstacle\n" {
		t.Fatalf("rollback touched the pre-existing target (err=%v data=%q)", err, string(data))
	}
	if len(journal.entries) != 0 {
		t.Fatalf("journal keeps %d entries after rollback, want 0", len(journal.entries))
	}
}

func TestGroupMigrationJournalRollbackRestoresMetaIdentityAndInvalidatesIndexes(t *testing.T) {
	base := t.TempDir()
	src, dst := filepath.Join(base, "src"), filepath.Join(base, "dst")
	id := "20261111-090200-c"
	sessionPath := artifactFixture(t, src, id, "global", "")

	// Record what the host hook is asked to invalidate. The hook is keyed by
	// session path (the root side takes the directory itself), so a rollback
	// reports each journaled move's target and source paths.
	var invalidated []string
	prev := topicSessionIndexInvalidator
	topicSessionIndexInvalidator = func(path string) { invalidated = append(invalidated, path) }
	t.Cleanup(func() { topicSessionIndexInvalidator = prev })

	journal := &GroupMigrationJournal{}
	moved, err := MigrateSessionArtifacts(src, dst, sessionPath, "project", filepath.Join(base, "project"), journal)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if scope, _ := readMetaIdentity(t, moved); scope != "project" {
		t.Fatalf("fixture: meta scope after move = %q, want project", scope)
	}
	// The move itself does not invalidate anything: that is the caller's job
	// (the root transaction does it per session after the move returns).
	if len(invalidated) != 0 {
		t.Fatalf("the move invalidated %d indexes, want 0 (rollback only)", len(invalidated))
	}

	journal.Rollback()

	assertFamilyLocation(t, id, src, dst)
	// Moving the files back is not enough: the .meta was rewritten to the
	// target identity after its move, so the rollback must restore the
	// pre-move identity too (half-migrated metadata is the red state).
	scope, workspaceRoot := readMetaIdentity(t, sessionPath)
	if scope != "global" || workspaceRoot != "" {
		t.Fatalf("meta identity after rollback = (%q, %q), want the pre-move (global, \"\")", scope, workspaceRoot)
	}
	if len(journal.entries) != 0 {
		t.Fatalf("journal keeps %d entries after rollback, want 0", len(journal.entries))
	}
	// Both directories of every journaled move are invalidated, newest move
	// first (the journal is walked in reverse).
	if len(invalidated) != 2*len(artifactFamily) {
		t.Fatalf("rollback invalidated %d paths, want %d (target + source per entry)", len(invalidated), 2*len(artifactFamily))
	}
	lastMoved := id + store.SessionMetaFileSuffix
	if invalidated[0] != filepath.Join(dst, lastMoved) || invalidated[1] != filepath.Join(src, lastMoved) {
		t.Fatalf("first invalidated pair = (%q, %q), want the newest move's target then source (%s)", invalidated[0], invalidated[1], lastMoved)
	}
}

func TestAppendUniqueDirSkipsEmptyAndDedupsCaseInsensitively(t *testing.T) {
	base := t.TempDir()
	a, b := filepath.Join(base, "Sessions-A"), filepath.Join(base, "Sessions-B")

	var dirs []string
	if got := AppendUniqueDir(dirs, "   "); len(got) != 0 {
		t.Fatalf("a blank entry was appended: %q", got)
	}
	dirs = AppendUniqueDir(dirs, "  "+a+"  ")
	if len(dirs) != 1 || dirs[0] != a {
		t.Fatalf("first entry = %q, want the trimmed %q", dirs, a)
	}
	dirs = AppendUniqueDir(dirs, a)
	dirs = AppendUniqueDir(dirs, strings.ToUpper(a))
	if len(dirs) != 1 {
		t.Fatalf("equivalent paths were appended twice (case-insensitive dedup lost): %q", dirs)
	}
	dirs = AppendUniqueDir(dirs, b)
	if len(dirs) != 2 || dirs[0] != a || dirs[1] != b {
		t.Fatalf("a different directory must be appended in order: %q", dirs)
	}
}

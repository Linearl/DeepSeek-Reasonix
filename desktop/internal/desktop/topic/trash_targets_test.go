package topic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// tl2065 续段 A（scca）域钉：AppendMissingFileTrashTargets 自 root
// topic_archive.go 迁入（死参 *App 删除）。生产调用链 =
// binds_topic.collectTopicTrashTargets 的 meta 补扫段（tl1404 缺失转录形态），
// root 侧端到端守卫 TestTrashTopicForceSurvivesMissingFileWithLiveLeaseResidue
// 继续覆盖装配面；本钉锁定域函数本体行为，破坏即红。

func writeBranchMeta(t *testing.T, transcriptPath, topicID string) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"id": "br_" + transcriptPath, "topic_id": topicID})
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	if err := os.WriteFile(transcriptPath+".meta", b, 0o644); err != nil {
		t.Fatalf("write meta: %v", err)
	}
}

func TestAppendMissingFileTrashTargetsAddsMissingTranscriptTargets(t *testing.T) {
	dir := t.TempDir()
	// 形态①（红）：meta 侧车仍指向 topicID，转录本体已消失——必须进回收集。
	missing := filepath.Join(dir, "20261024.session.jsonl")
	writeBranchMeta(t, missing, "topic_missing")
	// 形态②：转录仍在——目录索引已覆盖，不进回收集。
	present := filepath.Join(dir, "20261025.session.jsonl")
	writeBranchMeta(t, present, "topic_missing")
	if err := os.WriteFile(present, []byte("{}"), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	// 形态③：非会话形文件名的 meta——跳过（判形红线：notes.txt 非转录形）。
	stray := filepath.Join(dir, "notes.txt")
	writeBranchMeta(t, stray, "topic_missing")
	// 形态④：meta 属于其它 topic——跳过。
	other := filepath.Join(dir, "20261026.session.jsonl")
	writeBranchMeta(t, other, "topic_other_topic")

	got := map[string]bool{}
	addTarget := func(d, path string) error {
		if d != dir {
			t.Fatalf("addTarget dir = %s, want %s", d, dir)
		}
		got[path] = true
		return nil
	}
	if err := AppendMissingFileTrashTargets("topic_missing", dir, map[string]bool{}, addTarget); err != nil {
		t.Fatalf("AppendMissingFileTrashTargets: %v", err)
	}
	if !got[missing] {
		t.Fatal("missing-transcript session not added to trash targets")
	}
	for _, skipped := range []string{present, stray, other} {
		if got[skipped] {
			t.Fatalf("%s must not be added (present/foreign-shape/foreign-topic)", skipped)
		}
	}
}

func TestAppendMissingFileTrashTargetsGuardianShapeAndEmptyDir(t *testing.T) {
	dir := t.TempDir()
	// guardian 形（.guardian.jsonl）也是会话形——缺失时同样进回收集。
	guardian := filepath.Join(dir, "20261027.session.guardian.jsonl")
	writeBranchMeta(t, guardian, "topic_guardian")
	got := map[string]bool{}
	addTarget := func(_, path string) error { got[path] = true; return nil }
	if err := AppendMissingFileTrashTargets("topic_guardian", dir, map[string]bool{}, addTarget); err != nil {
		t.Fatalf("AppendMissingFileTrashTargets: %v", err)
	}
	if !got[guardian] {
		t.Fatal("missing guardian transcript not added to trash targets")
	}
	// 不存在的目录：无可补充目标，返回 nil（不报错）。
	if err := AppendMissingFileTrashTargets("topic_x", filepath.Join(dir, "nope"), map[string]bool{}, addTarget); err != nil {
		t.Fatalf("missing dir must be a no-op, got %v", err)
	}
}

func TestAppendMissingFileTrashTargetsPropagatesAddTargetError(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "20261028.session.jsonl")
	writeBranchMeta(t, missing, "topic_err")
	wantErr := os.ErrPermission
	addTarget := func(_, path string) error { return wantErr }
	if err := AppendMissingFileTrashTargets("topic_err", dir, map[string]bool{}, addTarget); err != wantErr {
		t.Fatalf("addTarget error must propagate, got %v", err)
	}
}

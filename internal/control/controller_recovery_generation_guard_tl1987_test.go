package control

import (
	"os"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// tl1987 验收（控制器侧）：跨进程时序下（主文件被更新代际进程重写），延迟
// 转正必须被进程代际闸拒绝——登记出队（零重试风暴）、控制器留在副本上继续
// 可用、主字节完整、用户可见 notice 恰好一条。破坏即红：移除
// applyPendingRecoveryPromotion 的 ErrLineageGenerationGuarded 分类（或移除
// agent.PromoteRecoveryBranchToMain 的闸调用），本测试的「留在副本/主字节
// 不动/恰一条 notice」三断言全红——那正是 tl1968 归因③的盖写现场。
func TestTL1987PromotionGuardDropsArmedPromotionAndStaysIsolated(t *testing.T) {
	dir := t.TempDir()
	sink := &recordingSink{}
	ctrlA, _, path := divergedControllers1352(t, dir, "shared.jsonl", sink)

	// fork 后：控制器在副本上（延迟转正已登记未结算）。
	if got := ctrlA.SessionPath(); got == path {
		t.Fatalf("fork must isolate first: controller still on the main file")
	}
	if n := recoveryCopyCount1352(t, path); n != 1 {
		t.Fatalf("recovery copies after the fork = %d, want 1", n)
	}
	mainBefore, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// 跨进程时序注入：主 lineage 由「更新代际」（更晚出生的进程）重写——
	// 20261203 现场：旧进程 36828 的 fork 晚于新进程 38624 的 diet 落盘。
	younger := time.Now().Add(time.Hour).UnixNano()
	if err := agent.UpdateBranchMeta(path, false, func(meta *agent.BranchMeta) error {
		meta.WriterStartedAt = younger
		meta.WriterID = "writer-new-38624"
		return nil
	}); err != nil {
		t.Fatalf("stamp younger generation onto the main meta: %v", err)
	}

	// 结算若干保存周期：首周期闸拒绝 + 出队；后续周期零重试（队列已空）。
	for range 4 {
		if err := ctrlA.SnapshotDurable(); err != nil {
			t.Fatalf("post-fork snapshot: %v", err)
		}
		if got := ctrlA.SessionPath(); got == path {
			t.Fatalf("promotion must never land while a newer generation owns the main lineage")
		}
	}
	if n := recoveryCopyCount1352(t, path); n != 1 {
		t.Fatalf("recovery copies must stay = 1 (the guard keeps the isolation), got %d", n)
	}
	// 主字节完整：新代际 lineage 一字未动（现场的 884 不被盖回）。
	mainAfter, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(mainAfter) != string(mainBefore) {
		t.Fatal("main transcript bytes must stay intact under the generation guard")
	}
	loaded, ok, err := agent.LoadBranchMeta(path)
	if err != nil || !ok {
		t.Fatalf("load main meta: ok=%v err=%v", ok, err)
	}
	if loaded.WriterStartedAt != younger || loaded.WriterID != "writer-new-38624" {
		t.Fatalf("main meta must keep the younger generation signature: %+v", loaded)
	}
	// 用户可见面恰好一条：notice 发一次（出队保证不成风暴）。
	var notices int
	for _, ev := range sink.all() {
		if ev.Kind == event.Notice && ev.Code == event.NoticeCodeSessionRecoveryNewerLineage {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("newer-lineage notices = %d, want exactly 1 (dequeue must stop the retries)", notices)
	}
	// 副本仍是控制器驻地且可继续保存（会话可用性无损，只是不再自动折回）。
	if !strings.Contains(ctrlA.SessionPath(), "-recovery-") {
		t.Fatalf("controller must stay on the recovery copy, got %s", ctrlA.SessionPath())
	}
}

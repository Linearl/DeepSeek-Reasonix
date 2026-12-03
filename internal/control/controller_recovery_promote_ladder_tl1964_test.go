package control

import (
	"os"
	"runtime"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/store"
)

// tl1964 验收：晋升拒绝后的升级阶梯（控制器侧）。
//
// 20261203 现场：主侧 inbox 目录挪名被第三方句柄拒（Access is denied），
// 每个保存周期（30s）一条 declined WARN 无限循环、无升级、用户不可见。
// 本测试钉住梯子的每一级：
//  1. 第 1–3 轮 canonical 名失败：只 WARN，计数累加；
//  2. 计满 3 轮：置升级位（下一轮换时间戳 staging 名），不开冷却；
//  3. 换名轮仍失败（源名本身被占，换名无解）：ERROR + 用户可见 notice +
//     开 10 分钟冷却；
//  4. 冷却窗口内：静默跳过（不重试、不重复征询）；
//  5. 冷却到期再失败：每冷却周期至多一条 notice；
//  6. 句柄释放后：换名轮成功，控制器回主文件。
//
// 占用形态用源侧车句柄（os.OpenFile 无 FILE_SHARE_DELETE）——与 tl1390
// 事务测试同一机制；换名对源侧占用无解，恰好落到「ERROR+notice」腿。
// 非 Windows 平台 rename 不被打开句柄阻挡，无法复现拒绝形态，跳过
// （canonical 名腿由 agent 包全平台测试与既有事务测试覆盖）。
func Test1964PromotionLadderEscalatesAndCoolsDown(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skipf("handle-denied renames need the Windows sharing mechanism (%s renames open files)", runtime.GOOS)
	}
	dir := t.TempDir()
	sink := &noticeSink{}
	ctrl, _, main := divergedControllers1352(t, dir, "stalled.jsonl", sink)
	copyPath := ctrl.SessionPath()
	if copyPath == main {
		t.Fatalf("harness must leave the controller on a recovery copy, on %s", copyPath)
	}
	ctrl.mu.Lock()
	pending := ctrl.pendingRecoveryPromotions
	ctrl.mu.Unlock()
	if len(pending) != 1 || pending[0].mainPath != main || pending[0].copyPath != copyPath {
		t.Fatalf("armed promotion = %+v, want one entry copy→main", pending)
	}

	stallNotices := func() (n int) {
		for _, e := range sink.events {
			if e.Kind == event.Notice && e.Code == event.NoticeCodeSessionRecoveryPromotionStalled {
				n++
			}
		}
		return n
	}
	adoptedNotices := func() (n int) {
		for _, e := range sink.events {
			if e.Kind == event.Notice && e.Code == event.NoticeCodeSessionRecoveryAdopted {
				n++
			}
		}
		return n
	}

	// 占住主 events 侧车源名：canonical 与时间戳名都换不动它（换名只换目标）。
	held, err := os.OpenFile(store.SessionEventLog(main), os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	snapshotRound := func() {
		t.Helper()
		if err := ctrl.SnapshotDurable(); err != nil {
			t.Fatalf("save-cycle snapshot: %v", err)
		}
	}
	peekPending := func() *recoveryPromotion {
		t.Helper()
		ctrl.mu.Lock()
		defer ctrl.mu.Unlock()
		if len(ctrl.pendingRecoveryPromotions) == 0 {
			t.Fatal("promotion entry must stay queued while declined")
		}
		return ctrl.pendingRecoveryPromotions[0]
	}

	// 第 1–2 轮：普通失败，WARN、计数累加、不升级。
	for i := 0; i < 2; i++ {
		snapshotRound()
		p := peekPending()
		if p.failures != i+1 {
			t.Fatalf("round %d failures = %d, want %d", i+1, p.failures, i+1)
		}
		if p.escalated {
			t.Fatalf("round %d must not arm escalation yet", i+1)
		}
		if !p.nextAttempt.IsZero() {
			t.Fatalf("round %d must not open a cooldown", i+1)
		}
	}
	if n := stallNotices(); n != 0 {
		t.Fatalf("pre-escalation rounds emitted %d stall notices, want 0", n)
	}

	// 第 3 轮：计满升级阈值——置升级位、不开冷却（下轮 30s 后即试新名）。
	snapshotRound()
	p := peekPending()
	if !p.escalated {
		t.Fatal("round 3 must arm the escalation (timestamped staging name)")
	}
	if !p.nextAttempt.IsZero() {
		t.Fatal("arming escalation must not open a cooldown")
	}
	if n := stallNotices(); n != 0 {
		t.Fatalf("round 3 emitted %d stall notices, want 0 (notice fires only after the escalated attempt also fails)", n)
	}

	// 第 4 轮（换名轮）：源名仍被占 → 失败 → ERROR + notice + 冷却。
	snapshotRound()
	p = peekPending()
	if p.failures != 4 {
		t.Fatalf("escalated round failures = %d, want 4", p.failures)
	}
	if p.nextAttempt.IsZero() || !time.Now().Before(p.nextAttempt) {
		t.Fatalf("escalated failure must open a cooldown, nextAttempt=%v", p.nextAttempt)
	}
	if n := stallNotices(); n != 1 {
		t.Fatalf("stall notices after the failed escalated attempt = %d, want 1", n)
	}
	if adoptedNotices() != 0 {
		t.Fatal("no adopted notice may fire while the promotion keeps declining")
	}

	// 冷却窗口内：静默跳过——不重试、不重复征询（验收①的「不重复征询」）。
	before := peekPending().failures
	snapshotRound()
	p = peekPending()
	if p.failures != before {
		t.Fatalf("cooldown window must skip the attempt entirely (failures %d → %d)", before, p.failures)
	}
	if n := stallNotices(); n != 1 {
		t.Fatalf("cooldown window must not re-notify, notices=%d", n)
	}

	// 冷却到期再失败：换名轮再试再败，每冷却周期至多一条 notice。
	// （直接在锁内改字段——不能包一层再调 peekPending，它与本处同锁。）
	ctrl.mu.Lock()
	if len(ctrl.pendingRecoveryPromotions) == 0 {
		ctrl.mu.Unlock()
		t.Fatal("promotion entry must stay queued")
	}
	ctrl.pendingRecoveryPromotions[0].nextAttempt = time.Now().Add(-time.Minute)
	ctrl.mu.Unlock()
	snapshotRound()
	p = peekPending()
	if p.failures != 5 {
		t.Fatalf("post-cooldown failures = %d, want 5", p.failures)
	}
	if p.nextAttempt.IsZero() || !time.Now().Before(p.nextAttempt) {
		t.Fatalf("post-cooldown failure must reopen the cooldown, nextAttempt=%v", p.nextAttempt)
	}
	if n := stallNotices(); n != 2 {
		t.Fatalf("stall notices after the second escalated failure = %d, want 2 (one per cooldown)", n)
	}

	// 句柄释放 → 手动到期（真实冷却 10 分钟，测试不等）→ 换名轮成功收口。
	held.Close()
	ctrl.mu.Lock()
	if len(ctrl.pendingRecoveryPromotions) == 0 {
		ctrl.mu.Unlock()
		t.Fatal("promotion entry must stay queued")
	}
	ctrl.pendingRecoveryPromotions[0].nextAttempt = time.Time{}
	ctrl.mu.Unlock()
	for range 6 {
		snapshotRound()
		if ctrl.SessionPath() == main {
			break
		}
	}
	if got := ctrl.SessionPath(); got != main {
		t.Fatalf("after the handle is released the promotion must land back on the main file, on %s", got)
	}
	if _, err := os.Lstat(copyPath); !os.IsNotExist(err) {
		t.Fatalf("recovery copy must rename onto the main file, lstat err=%v", err)
	}
	if n := stallNotices(); n != 2 {
		t.Fatalf("success must not emit further stall notices, notices=%d", n)
	}
	if adoptedNotices() == 0 {
		t.Fatal("the landing must fire the regular adopted notice")
	}
}

package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"reasonix/internal/store"
)

// tl1964 验收：晋升拒绝（rename Access denied）后的升级换名路径。
//
// 20261203 现场：主侧 inbox 目录挪进固定 .promote-staging 名时被第三方句柄
// 拒（Access is denied），转正器每 30s 无限重试、无升级路径。本文件钉三面：
//  1. 名字形状单元：tag 形态与残留识别（全平台）；
//  2. 崩溃续跑认时间戳变体残留（全平台——纯 rename 语义）；
//  3. Windows 句柄占用腿：canonical staging 目标名被占 → 换 tag 名必成功
//     （验收①「换名重试成功」腿）；源名被占则换名无解（控制器侧的
//     ERROR+notice 腿由 control 包梯子测试钉）。

func Test1964StagingNameShapes(t *testing.T) {
	const base = `C:\proj\collab.inbox`
	if got := stagingNameFor(base, ""); got != base+promoteStagingSuffix {
		t.Fatalf("canonical staging name = %q", got)
	}
	if got := stagingNameFor(base, "20261203T132259"); got != base+promoteStagingSuffix+"-20261203T132259" {
		t.Fatalf("tagged staging name = %q", got)
	}
	cases := []struct {
		name, baseName string
		want           bool
	}{
		{"collab.inbox.promote-staging", "collab.inbox", true},
		{"collab.inbox.promote-staging-20261203T132259", "collab.inbox", true},
		{"collab.inbox.promote-staging2", "collab.inbox", false},
		{"collab.inbox", "collab.inbox", false},
		{"collab.inbox.meta", "collab.inbox", false},
		{"other.inbox.promote-staging", "collab.inbox", false},
	}
	for _, tc := range cases {
		if got := isPromoteStagingName(tc.name, tc.baseName); got != tc.want {
			t.Fatalf("isPromoteStagingName(%q, %q) = %v, want %v", tc.name, tc.baseName, got, tc.want)
		}
	}
}

func Test1964StagingLeftoversGroupCanonicalBeforeTagged(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "collab.inbox")
	canonical := base + promoteStagingSuffix
	taggedOld := base + promoteStagingSuffix + "-20261201T090000"
	taggedNew := base + promoteStagingSuffix + "-20261203T132259"
	for _, p := range []string{taggedNew, canonical, taggedOld, base} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	grouped := promoteStagingLeftoversByBase(dir, []string{base})
	got := grouped[base]
	if len(got) != 3 || got[0] != canonical || got[1] != taggedOld || got[2] != taggedNew {
		t.Fatalf("leftovers = %v, want canonical first then tags chronological", got)
	}
	if _, ok := grouped[filepath.Join(dir, "collab.events.jsonl")]; ok {
		t.Fatal("bases without leftovers must be absent from the grouping")
	}
}

func Test1964ResumeRecognizesTaggedStagingLeftover(t *testing.T) {
	// 崩溃点在换位中间、残留是时间戳名（升级轮崩溃）：无选项续跑应先把
	// 主字节归还主名，再照常换位转正，最终两种形态的 staging 都零残留。
	dir := seedTL1390Promotion(t, t.TempDir(), true, true)
	main := filepath.Join(dir, tl1390MainPath)
	copyPath := filepath.Join(dir, tl1390CopyPath)
	tagged := store.SessionEventLog(main) + promoteStagingSuffix + "-20261203T132259"
	if err := os.Rename(store.SessionEventLog(main), tagged); err != nil {
		t.Fatal(err)
	}
	if _, err := PromoteRecoveryBranchToMain(copyPath, main); err != nil {
		t.Fatalf("resume must recognize the tagged leftover: %v", err)
	}
	assertNoTL1964StagingLeftovers(t, dir)
	raw, err := os.ReadFile(store.SessionEventLog(main))
	if err != nil || string(raw) != "events-new" {
		t.Fatalf("main event log must hold promoted copy bytes, err=%v raw=%q", err, string(raw))
	}
}

func Test1964ResumeRecognizesTaggedDirectoryLeftover(t *testing.T) {
	// 现场同款（20261203：collab.inbox 是目录）：换位清单含目录侧车，
	// 目录的时间戳 staging 残留同样要被续跑认出归还主名、并照常换位。
	dir := seedTL1390Promotion(t, t.TempDir(), true, true)
	main := filepath.Join(dir, tl1390MainPath)
	copyPath := filepath.Join(dir, tl1390CopyPath)
	if err := os.Mkdir(store.SessionInboxDir(main), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTL1390File(t, filepath.Join(store.SessionInboxDir(main), "queued.json"), "inbox-old")
	if err := os.Mkdir(store.SessionInboxDir(copyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTL1390File(t, filepath.Join(store.SessionInboxDir(copyPath), "queued.json"), "inbox-new")
	tagged := store.SessionInboxDir(main) + promoteStagingSuffix + "-20261203T132259"
	if err := os.Rename(store.SessionInboxDir(main), tagged); err != nil {
		t.Fatal(err)
	}
	if _, err := PromoteRecoveryBranchToMain(copyPath, main); err != nil {
		t.Fatalf("resume must recognize the tagged directory leftover: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(store.SessionInboxDir(main), "queued.json"))
	if err != nil || string(raw) != "inbox-new" {
		t.Fatalf("promoted main inbox must hold the copy bytes, err=%v raw=%q", err, string(raw))
	}
	if _, err := os.Lstat(store.SessionInboxDir(copyPath)); !os.IsNotExist(err) {
		t.Fatalf("copy inbox must rename onto the main name, lstat err=%v", err)
	}
	// 目录侧车不进白名单归档（backupSessionFiles 只复制普通文件）：本轮换位
	// 产生的 canonical staging 目录持有原始主字节且是唯一副本——按「白名单外
	// 字节绝不删」纪律保持 inert 残留（os.Remove 对非空目录必败，WARN 即处置）。
	// 时间戳变体不残留（被续跑归还主名、本轮 staging 只剩这一件）。
	leftover := store.SessionInboxDir(main) + promoteStagingSuffix
	if raw, err := os.ReadFile(filepath.Join(leftover, "queued.json")); err != nil || string(raw) != "inbox-old" {
		t.Fatalf("canonical dir staging must remain as the inert keeper of unarchived bytes, err=%v raw=%q", err, string(raw))
	}
	assertNoTL1964TaggedStagingLeftovers(t, dir)
	for _, gone := range []string{
		store.SessionMeta(main) + promoteStagingSuffix,
		store.SessionEventLog(main) + promoteStagingSuffix,
		store.SessionTurnEventLog(main) + promoteStagingSuffix,
	} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("file sidecar staging must clean up, lstat %s err=%v", gone, err)
		}
	}
}

// 事故形态（20261203）：canonical staging 名被不带 share-delete 的句柄占住
// （现场是 inbox 目录挪名被拒 + stale staging 清不掉同锁族），主名与副本名
// 侧车都在。对照腿：canonical 名换位必败；升级腿：换时间戳目标名绕开占用，
// 转正一次成功、tag 残留自清、被占的 canonical 残留原地不动（inert）。
func Test1964EscalatedTagDodgesHeldCanonicalStagingTarget(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skipf("staging-target handle denial is the Windows mechanism (%s renames open files)", runtime.GOOS)
	}
	dir := seedTL1390Promotion(t, t.TempDir(), true, true)
	main := filepath.Join(dir, tl1390MainPath)
	copyPath := filepath.Join(dir, tl1390CopyPath)
	canonical := store.SessionEventLog(main) + promoteStagingSuffix
	// 构造上一轮回滚后的现场：主 events 已挪进 canonical staging，主名又被
	// 占据（现场里是副本字节；字节内容对本机制无关紧要）。
	if err := os.Rename(store.SessionEventLog(main), canonical); err != nil {
		t.Fatal(err)
	}
	writeTL1390File(t, store.SessionEventLog(main), "events-old")
	held, err := os.OpenFile(canonical, os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	// 对照腿（破坏即红的对偶：无升级手段时现场必卡死）。
	if _, err := PromoteRecoveryBranchToMain(copyPath, main); err == nil {
		t.Fatal("promotion must decline while the canonical staging target is held")
	}
	// decline 后零半搬：副本侧车原位、主侧车字节原位、canonical 残留仍在。
	for _, p := range []struct{ path, want string }{
		{copyPath, tl1390CopyBytes},
		{store.SessionMeta(copyPath), "meta-new"},
		{store.SessionEventLog(copyPath), "events-new"},
		{store.SessionTurnEventLog(copyPath), "turns-new"},
		{main, tl1390MainBytes},
		{store.SessionMeta(main), "meta-old"},
		{store.SessionEventLog(main), "events-old"},
		{store.SessionTurnEventLog(main), "turns-old"},
	} {
		raw, err := os.ReadFile(p.path)
		if err != nil || string(raw) != p.want {
			t.Fatalf("declined promotion must leave bytes intact: %s err=%v raw=%q", p.path, err, string(raw))
		}
	}
	if _, err := os.Lstat(canonical); err != nil {
		t.Fatalf("held canonical staging must stay in place, lstat err=%v", err)
	}

	// 升级腿：换时间戳目标名绕开被占的 canonical 名。
	archived, err := PromoteRecoveryBranchToMain(copyPath, main, WithStagingTag("20261203T132259"))
	if err != nil {
		t.Fatalf("escalated attempt must dodge the held staging name: %v", err)
	}
	if archived == "" {
		t.Fatal("displaced main bytes must be archived by the allowlist backup")
	}
	for _, p := range []struct{ path, want string }{
		{main, tl1390CopyBytes},
		{store.SessionMeta(main), "meta-new"},
		{store.SessionEventLog(main), "events-new"},
		{store.SessionTurnEventLog(main), "turns-new"},
	} {
		raw, err := os.ReadFile(p.path)
		if err != nil || string(raw) != p.want {
			t.Fatalf("promoted main must hold copy bytes: %s err=%v raw=%q", p.path, err, string(raw))
		}
	}
	for _, gone := range []string{copyPath, store.SessionMeta(copyPath), store.SessionEventLog(copyPath), store.SessionTurnEventLog(copyPath)} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s must be gone after promotion, lstat err=%v", gone, err)
		}
	}
	assertNoTL1964TaggedStagingLeftovers(t, dir)
	// 被占的 canonical 残留无解、原地不动（inert：字节已在白名单归档里）。
	if _, err := os.Lstat(canonical); err != nil {
		t.Fatalf("held canonical staging stays as an inert leftover, lstat err=%v", err)
	}
}

func assertNoTL1964TaggedStagingLeftovers(t *testing.T, dir string) {
	t.Helper()
	leftovers, err := filepath.Glob(filepath.Join(dir, "*"+promoteStagingSuffix+"-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("tagged staging leftovers after promotion: %v", leftovers)
	}
}

func assertNoTL1964StagingLeftovers(t *testing.T, dir string) {
	t.Helper()
	assertNoStagingLeftovers(t, dir)
	assertNoTL1964TaggedStagingLeftovers(t, dir)
}

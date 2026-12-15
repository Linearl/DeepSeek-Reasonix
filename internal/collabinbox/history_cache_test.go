package collabinbox

// tl2233 方案 A（后端索引缓存）的验收与「破坏即红」对偶。
//
// 命中/未命中不用计数器观察，而用一个行为证据：楔住 .mail.lock 之后，
// 任何真正走 mail.History 的读取必然降级（Degraded=true，任务511 契约）；
// 命中缓存的读取根本不碰传输层，数据照常。于是：
//     楔锁后不降级 ⇔ 命中缓存；楔锁后降级 ⇔ 走了真实扫描。
//
// 新鲜度对偶（任务书验收 3）：新信到达 / 已读游标变化 / 清理 / 删除之后，
// 下一次读取必须看到变化——缓存失效哨兵的单测。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/filelock"
	"reasonix/internal/sessioncollab"
)

// withQuietWindow pins the admission window for one test and isolates the
// process-level cache (reset before and after).
func withQuietWindow(t *testing.T, window time.Duration) {
	t.Helper()
	old := historyCacheQuietWindow
	historyCacheQuietWindow = window
	historyCacheReset()
	t.Cleanup(func() {
		historyCacheQuietWindow = old
		historyCacheReset()
	})
}

// wedgeMailLock holds the transport lock exclusively for the rest of the test:
// a read that still reaches mail.History degrades.
func wedgeMailLock(t *testing.T, store *Store) {
	t.Helper()
	release, err := filelock.TryAcquire(filepath.Join(store.mailDir, ".mail.lock"))
	if err != nil {
		t.Fatalf("wedge the mail lock: %v", err)
	}
	t.Cleanup(release)
}

func listOK(t *testing.T, store *Store) Snapshot {
	t.Helper()
	return listWithin(t, store, 10*time.Second)
}

// listWithin bounds the lock wait: a read that reaches mail.History under a
// wedge queues until the ctx deadline and then degrades, so wedged reads use a
// short budget (a cache hit returns at once either way).
func listWithin(t *testing.T, store *Store, budget time.Duration) Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	snap, err := store.List(ctx, Query{}, false)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return snap
}

func readFlagOf(snap Snapshot, id string) bool {
	for _, e := range snap.Entries {
		if e.ID == id {
			return e.Read
		}
	}
	return false
}

func deliverTo(t *testing.T, mail *sessioncollab.MailStore, id, body string) sessioncollab.MailMessage {
	t.Helper()
	out, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{
		ID: id, From: "sc_peer", To: "sc_me", Body: body, At: 1_700_000_000_000,
	})
	if err != nil {
		t.Fatalf("deliver %s: %v", id, err)
	}
	return out
}

// backdateMailFiles moves every file's mtime into the past so the directory
// counts as quiet under the default window (no sleeping in tests).
func backdateMailFiles(t *testing.T, dir string, age time.Duration) {
	t.Helper()
	old := time.Now().Add(-age)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if err := os.Chtimes(filepath.Join(dir, e.Name()), old, old); err != nil {
			t.Fatal(err)
		}
	}
}

// 验收 1：二次读取复用缓存——传输层被楔住时数据照常、不降级（命中证据）。
func TestHistoryCacheWarmReadSkipsTransportScan(t *testing.T) {
	store, mail := fixtureStore(t)
	deliverTo(t, mail, "msg_warm_1", "warm body 1")
	deliverTo(t, mail, "msg_warm_2", "warm body 2")
	withQuietWindow(t, 0)

	cold := listOK(t, store)
	if cold.Degraded || cold.Total != 2 {
		t.Fatalf("cold read: degraded=%v total=%d, want clean 2", cold.Degraded, cold.Total)
	}

	wedgeMailLock(t, store)
	// 对照：此刻若走真实扫描必然降级（既有契约 TestMailLockBusyMarksSnapshotDegraded）。
	warm := listWithin(t, store, 300*time.Millisecond)
	if warm.Degraded {
		t.Fatal("warm read reached mail.History under a wedged lock — the cache did not serve it")
	}
	if warm.Total != 2 {
		t.Fatalf("warm read total=%d, want 2 (the cached rows)", warm.Total)
	}
}

// 缓存是进程级的：桌面绑定每次请求新建 Store（collab.InboxStore），新实例
// 同样命中；实例级缓存会让这条红（生产环境永远不命中）。
func TestHistoryCacheIsSharedAcrossStoreInstances(t *testing.T) {
	store, mail := fixtureStore(t)
	deliverTo(t, mail, "msg_inst_1", "instance body 1")
	withQuietWindow(t, 0)
	listOK(t, store) // 冷读建立缓存

	wedgeMailLock(t, store)
	again := listWithin(t, New(store.mailDir, nil), 300*time.Millisecond) // 全新实例，同一信件目录
	if again.Degraded || again.Total != 1 {
		t.Fatalf("a fresh Store over the same dir must hit the process-level cache: degraded=%v total=%d", again.Degraded, again.Total)
	}
}

// 新鲜度对偶 ①：新信到达（另一进程视角 = 另一个 MailStore 实例直接投递）后，
// 下一次读取必须看到——包括经缓存「应该命中」的全新 Store 实例。
func TestHistoryCacheSeesNewMailFromAnotherWriter(t *testing.T) {
	store, mail := fixtureStore(t)
	deliverTo(t, mail, "msg_new_1", "existing body 1")
	withQuietWindow(t, 0)
	if snap := listOK(t, store); snap.Total != 1 {
		t.Fatalf("baseline total=%d, want 1", snap.Total)
	}

	// 另一个「进程」投递新信（同一目录的另一个 MailStore 实例）。
	other := sessioncollab.NewMailStore(store.mailDir)
	deliverTo(t, other, "msg_new_2", "arrived after the cache warmed 2")

	snap := listOK(t, New(store.mailDir, nil))
	if snap.Total != 2 || snap.AllTotal != 2 {
		t.Fatalf("after new mail Total=%d AllTotal=%d, want 2/2 — the cache must miss on any write", snap.Total, snap.AllTotal)
	}
}

// 新鲜度对偶 ②：已读游标变化（另一进程推进 seen）后，下一次读取必须反映。
func TestHistoryCacheSeesCursorAdvanceFromAnotherWriter(t *testing.T) {
	store, mail := fixtureStore(t)
	deliverTo(t, mail, "msg_seen_1", "to be read 1")
	deliverTo(t, mail, "msg_seen_2", "still unread 2")
	withQuietWindow(t, 0)
	if snap := listOK(t, store); readFlagOf(snap, "msg_seen_1") {
		t.Fatal("precondition: msg_seen_1 starts unread")
	}

	other := sessioncollab.NewMailStore(store.mailDir)
	if err := other.AckWithOwner(context.Background(), sessioncollab.AckOwnerCollabInboxIndex, "sc_me", "msg_seen_1"); err != nil {
		t.Fatalf("ack: %v", err)
	}

	snap := listOK(t, New(store.mailDir, nil))
	if !readFlagOf(snap, "msg_seen_1") {
		t.Fatal("the cursor advance (seen file replaced) must invalidate the cache — the entry still shows unread")
	}
	if readFlagOf(snap, "msg_seen_2") {
		t.Fatal("msg_seen_2 was never acked; the cursor must not bleed")
	}
}

// 新鲜度对偶 ③④：清理（保留期裁剪，另一进程执行）与删除（经本 Store 写口）
// 之后，下一次读取必须反映。
func TestHistoryCacheSeesPruneAndDelete(t *testing.T) {
	store, mail := fixtureStore(t)
	now := store.now()
	// 一封 30 天前的旧信 + 一封 1 天前的新信（保留期内，裁剪后应留下）。
	if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{
		ID: "msg_old_1", From: "sc_peer", To: "sc_me", Body: "an old letter", At: now - 30*dayMs,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{
		ID: "msg_keep_1", From: "sc_peer", To: "sc_me", Body: "a recent letter", At: now - dayMs,
	}); err != nil {
		t.Fatal(err)
	}
	withQuietWindow(t, 0)
	if snap := listOK(t, store); snap.Total != 2 {
		t.Fatalf("baseline total=%d, want 2", snap.Total)
	}

	// ③ 清理：另一进程按 7 天保留期裁剪。
	other := sessioncollab.NewMailStore(store.mailDir)
	if _, err := other.PruneInbox(context.Background(), now-7*dayMs); err != nil {
		t.Fatalf("prune: %v", err)
	}
	snap := listOK(t, New(store.mailDir, nil))
	if snap.Total != 1 || snap.Entries[0].ID != "msg_keep_1" {
		t.Fatalf("after the prune Total=%d, want exactly msg_keep_1 — the pruned letter must leave the view", snap.Total)
	}

	// ④ 删除：经本 Store 的删除写口（直接重写信箱文件）。
	if _, err := store.Delete(context.Background(), []string{"msg_keep_1"}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	snap = listOK(t, New(store.mailDir, nil))
	if snap.Total != 0 || snap.AllTotal != 0 {
		t.Fatalf("after the delete Total=%d AllTotal=%d, want 0/0", snap.Total, snap.AllTotal)
	}
}

// 静默窗口准入（哨兵的经典漏洞封堵）：mtime 有时钟粒度，同一滴答内的「同尺寸
// 重写」前后指纹完全相同。刚写完的目录不准入，所以第二次读走真实扫描、看到
// 新游标。去掉静默准入（刚写完也准入）本测试立即红——那正是「已读后仍显示
// 未读且永不自愈」的持久陈旧形态。
//
// 用例刻意取对哨兵最坏的情形：重写后把 mtime 拨回原值（大小、mtime 全同）。
func TestHistoryCacheQuietWindowGuardsSameSizeRewrite(t *testing.T) {
	store, mail := fixtureStore(t)
	deliverTo(t, mail, "msg_tick_0001", "tick body 1")
	deliverTo(t, mail, "msg_tick_0002", "tick body 2")
	// 默认窗口（2s）——本测试只在默认值下有意义。
	if historyCacheQuietWindow <= 0 {
		t.Fatal("precondition: this test needs the default (positive) quiet window")
	}
	seenPath := filepath.Join(store.mailDir, "sc_me.seen.json")
	writeSeen := func(id string) {
		b, _ := json.MarshalIndent([]string{id}, "", "  ")
		if err := os.WriteFile(seenPath, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	writeSeen("msg_tick_0001")
	before, err := os.Stat(seenPath)
	if err != nil {
		t.Fatal(err)
	}
	snap := listOK(t, store)
	if !readFlagOf(snap, "msg_tick_0001") || readFlagOf(snap, "msg_tick_0002") {
		t.Fatalf("first read: read flags = (%v, %v), want (true, false)",
			readFlagOf(snap, "msg_tick_0001"), readFlagOf(snap, "msg_tick_0002"))
	}

	// 同尺寸重写 + mtime 拨回原值：对元数据哨兵而言与之前完全无法区分。
	writeSeen("msg_tick_0002")
	if err := os.Chtimes(seenPath, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	snap = listOK(t, store)
	if !readFlagOf(snap, "msg_tick_0002") || readFlagOf(snap, "msg_tick_0001") {
		t.Fatalf("after the same-size rewrite: read flags = (%v, %v), want (false, true) — a mid-tick scan must never become the cached copy",
			readFlagOf(snap, "msg_tick_0001"), readFlagOf(snap, "msg_tick_0002"))
	}
}

// 静默超过窗口后准入：之后的读取命中（楔锁不降级为证据）。至此「任何写入
// 必然改 mtime」的不变式成立——准入时的 mtime 都早于准入时刻 ≥ 一个窗口。
func TestHistoryCacheAdmitsOnceDirectoryIsQuiet(t *testing.T) {
	store, mail := fixtureStore(t)
	deliverTo(t, mail, "msg_quiet_1", "quiet body 1")
	backdateMailFiles(t, store.mailDir, time.Hour)

	if snap := listOK(t, store); snap.Degraded || snap.Total != 1 {
		t.Fatalf("cold read on a quiet dir: degraded=%v total=%d", snap.Degraded, snap.Total)
	}
	wedgeMailLock(t, store)
	if snap := listWithin(t, New(store.mailDir, nil), 300*time.Millisecond); snap.Degraded || snap.Total != 1 {
		t.Fatalf("a quiet-admitted cache must serve later reads: degraded=%v total=%d", snap.Degraded, snap.Total)
	}
}

// 降级结果永不准入：锁繁忙时 History 返回空行集 + degraded，这份「因锁而空」
// 的结果若进了缓存，锁恢复之后面板会一直显示空。
func TestHistoryCacheNeverAdmitsDegradedScan(t *testing.T) {
	store, mail := fixtureStore(t)
	deliverTo(t, mail, "msg_degraded_1", "real data on disk")
	withQuietWindow(t, 0)
	backdateMailFiles(t, store.mailDir, time.Hour) // 目录本身是静默的（否则不准入的理由有两个，分不清）
	lockPath := filepath.Join(store.mailDir, ".mail.lock")

	wedge, err := filelock.TryAcquire(lockPath)
	if err != nil {
		t.Fatalf("wedge the mail lock: %v", err)
	}
	if snap := listWithin(t, store, 300*time.Millisecond); !snap.Degraded || snap.Total != 0 {
		wedge()
		t.Fatalf("precondition: the wedged read degrades, got degraded=%v total=%d", snap.Degraded, snap.Total)
	}
	wedge()
	// 锁已释放：下一次读必须重新扫描拿到真实数据。若那份「因锁而空」的结果被
	// 准入，这里会命中缓存 → total 仍为 0。
	snap := listOK(t, store)
	if snap.Degraded || snap.Total != 1 {
		t.Fatalf("after the lock frees: degraded=%v total=%d, want clean 1 — a degraded scan must never be cached", snap.Degraded, snap.Total)
	}
	// 这份干净扫描发生在静默目录上 → 准入；再次楔锁即由缓存照常回答。
	wedge2, err := filelock.TryAcquire(lockPath)
	if err != nil {
		t.Fatalf("re-wedge the mail lock: %v", err)
	}
	if snap := listWithin(t, store, 300*time.Millisecond); snap.Degraded || snap.Total != 1 {
		wedge2()
		t.Fatalf("the clean scan on a quiet dir must be admitted: degraded=%v total=%d", snap.Degraded, snap.Total)
	}
	wedge2()
}

// 指纹只跟踪索引输入：信箱与游标文件；其他文件（发件日志、锁、侧车）不参与。
func TestFingerprintMailDirTracksOnlyIndexInputs(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	empty := fingerprintMailDir(dir)
	if !empty.ok || empty.value != "" || !empty.newestMod.IsZero() {
		t.Fatalf("empty dir: ok=%v value=%q newest=%v, want ok with an empty fingerprint", empty.ok, empty.value, empty.newestMod)
	}
	if !empty.quiet(time.Now()) {
		t.Fatal("a directory without mail data files is quiet by definition")
	}
	if bad := fingerprintMailDir(filepath.Join(dir, "missing")); bad.ok {
		t.Fatal("an unreadable directory must report ok=false so the caller bypasses the cache")
	}

	write("a.inbox.jsonl", "{}\n")
	withInbox := fingerprintMailDir(dir)
	if !strings.Contains(withInbox.value, "a.inbox.jsonl|") {
		t.Fatalf("inbox file missing from fingerprint %q", withInbox.value)
	}
	write("a.seen.json", "[]")
	withSeen := fingerprintMailDir(dir)
	if !strings.Contains(withSeen.value, "a.seen.json|") {
		t.Fatalf("seen file missing from fingerprint %q", withSeen.value)
	}
	// 非索引输入：指纹必须不变。
	write("a.sent.jsonl", "{}\n")
	write(".mail.lock", "")
	write(".mail.lock.holder", "pid=1")
	write("collab-inbox-state.json", "{}")
	write("notes.txt", "unrelated")
	if fp := fingerprintMailDir(dir); fp.value != withSeen.value {
		t.Fatal("files History never reads must not change the fingerprint")
	}
	// 大小变化（追加投递）→ 指纹变。
	write("a.inbox.jsonl", "{}\n{}\n")
	if fp := fingerprintMailDir(dir); fp.value == withSeen.value {
		t.Fatal("an inbox append must change the fingerprint")
	}
	// 文件消失（信箱被删）→ 指纹变。
	if err := os.Remove(filepath.Join(dir, "a.seen.json")); err != nil {
		t.Fatal(err)
	}
	afterRemove := fingerprintMailDir(dir)
	if strings.Contains(afterRemove.value, "a.seen.json") {
		t.Fatal("a removed cursor file must leave the fingerprint")
	}
}

// 调用方拿到的是副本：改自己那份不得污染缓存（History 历来每次返回新切片，
// buildIndex 的调用方之间也不共享底层数组）。
func TestHistoryCacheHandsOutIndependentCopies(t *testing.T) {
	withQuietWindow(t, 0)
	rows := []sessioncollab.HistoryRow{{Mailbox: "a", Mail: sessioncollab.MailMessage{ID: "m1", Body: "original"}}}
	fp := mailFingerprint{value: "fp", ok: true}
	historyCachePut("dirA", fp, rows)

	first, ok := historyCacheGet("dirA", fp)
	if !ok {
		t.Fatal("expected a hit")
	}
	first[0].Mail.Body = "mutated by a caller"
	first[0].Mailbox = "hijacked"
	second, ok := historyCacheGet("dirA", fp)
	if !ok || second[0].Mail.Body != "original" || second[0].Mailbox != "a" {
		t.Fatalf("a caller's mutation leaked into the cache: ok=%v body=%q mailbox=%q", ok, second[0].Mail.Body, second[0].Mailbox)
	}

	// 键是目录：另一个目录即便指纹相同也不得串台。
	if _, ok := historyCacheGet("dirB", fp); ok {
		t.Fatal("cache entries must not cross mail directories")
	}
	// 指纹不同（目录有写入）→ 未命中。
	if _, ok := historyCacheGet("dirA", mailFingerprint{value: "fp-after-write", ok: true}); ok {
		t.Fatal("a changed fingerprint must miss")
	}
}

// 容量有界：超出上限时淘汰最久未用的目录（测试二进制生命周期内目录数不限）。
func TestHistoryCacheEvictsLeastRecentlyUsed(t *testing.T) {
	withQuietWindow(t, 0)
	fp := mailFingerprint{value: "fp", ok: true}
	for i := 0; i < historyCacheMaxDirs+1; i++ {
		historyCachePut(fmt.Sprintf("dir%d", i), fp, nil)
	}
	historyCache.Lock()
	size := len(historyCache.entries)
	_, firstStillThere := historyCache.entries["dir0"]
	historyCache.Unlock()
	if size != historyCacheMaxDirs {
		t.Fatalf("cache holds %d entries, want the bound %d", size, historyCacheMaxDirs)
	}
	if firstStillThere {
		t.Fatal("the least recently used directory must be evicted first")
	}
}

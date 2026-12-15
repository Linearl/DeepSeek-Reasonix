package collabinbox

// tl2231：信件页计数双数字（筛选命中/全库总数）的后端验收。
// 口径：Total=当前筛选命中条目数（跟随筛选与「显示已隐藏」）；AllTotal=全库
// 条目数（含已隐藏，与筛选无关）。两者都是折叠后条目口径，与面板渲染一致。
// 破坏即红对偶：分母绝不允许随筛选、隐藏态、截断（懒加载页大小）漂移。

import (
	"context"
	"testing"

	"reasonix/internal/sessioncollab"
)

// 全库 6 封：4 封 alice→bob，2 封 bob→alice。
func allTotalFixture(t *testing.T) (*Store, *sessioncollab.MailStore) {
	t.Helper()
	store, mail := fixtureStore(t)
	now := store.now()
	for i := 0; i < 4; i++ {
		deliver(t, mail, sessioncollab.MailMessage{
			From: "sc_alice", To: "sc_bob", Body: "alice says " + string(rune('a'+i)),
			At: now - int64(10-i)*dayMs,
		})
	}
	for i := 0; i < 2; i++ {
		deliver(t, mail, sessioncollab.MailMessage{
			From: "sc_bob", To: "sc_alice", Body: "bob replies " + string(rune('a'+i)),
			At: now - int64(20-i)*dayMs,
		})
	}
	return store, mail
}

// 验收 2：无筛选时 N/N（两数相等）。
func TestAllTotalUnfilteredMatches(t *testing.T) {
	store, _ := allTotalFixture(t)
	snap, err := store.List(context.Background(), Query{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Total != 6 || snap.AllTotal != 6 {
		t.Fatalf("unfiltered Total=%d AllTotal=%d, want 6/6", snap.Total, snap.AllTotal)
	}
}

// 验收 1：筛选命中数实时跟随；分母纹丝不动。
func TestAllTotalStableUnderFilter(t *testing.T) {
	store, _ := allTotalFixture(t)
	snap, err := store.List(context.Background(), Query{From: "sc_alice"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Total != 4 {
		t.Fatalf("from=alice Total=%d, want 4", snap.Total)
	}
	if snap.AllTotal != 6 {
		t.Fatalf("from=alice AllTotal=%d, want 6 (denominator ignores the filter)", snap.AllTotal)
	}
	snap, err = store.List(context.Background(), Query{To: "sc_bob"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Total != 4 || snap.AllTotal != 6 {
		t.Fatalf("to=bob Total=%d AllTotal=%d, want 4/6", snap.Total, snap.AllTotal)
	}
}

// 口径：分母含已隐藏——dismiss 一封后默认视图分子减一、分母不变；
// 「显示已隐藏」口径（IncludeDismissed）下分子回到全量。
func TestAllTotalIncludesDismissed(t *testing.T) {
	store, _ := allTotalFixture(t)
	first, err := store.List(context.Background(), Query{}, false)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{first.Entries[0].ID}
	if _, err := store.Dismiss(context.Background(), ids); err != nil {
		t.Fatal(err)
	}
	hidden, err := store.List(context.Background(), Query{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if hidden.Total != 5 {
		t.Fatalf("after dismiss Total=%d, want 5 (dismissed leaves the default view)", hidden.Total)
	}
	if hidden.AllTotal != 6 {
		t.Fatalf("after dismiss AllTotal=%d, want 6 (denominator counts hidden mail)", hidden.AllTotal)
	}
	shown, err := store.List(context.Background(), Query{IncludeDismissed: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if shown.Total != 6 || shown.AllTotal != 6 {
		t.Fatalf("include-dismissed Total=%d AllTotal=%d, want 6/6", shown.Total, shown.AllTotal)
	}
}

// 验收 3：截断（懒加载小页）不影响两个数——是总数不是已加载条数。
func TestAllTotalUnaffectedByTruncation(t *testing.T) {
	store, _ := allTotalFixture(t)
	snap, err := store.List(context.Background(), Query{Limit: 2}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Truncated {
		t.Fatalf("limit=2 should truncate a 6-entry library")
	}
	if snap.Returned != 2 {
		t.Fatalf("Returned=%d, want 2 (the loaded page)", snap.Returned)
	}
	if snap.Total != 6 || snap.AllTotal != 6 {
		t.Fatalf("truncated Total=%d AllTotal=%d, want 6/6 (true totals, not loaded rows)", snap.Total, snap.AllTotal)
	}
}

// 新信到达（写侧落盘）后计数立即跟上——同一 Store 实例上的后续 List 必须
// 看到增长（tl2233 索引缓存的「破坏即红」对偶：缓存绝不能掩盖新数据）。
func TestAllTotalTracksNewMail(t *testing.T) {
	store, mail := allTotalFixture(t)
	ctx := context.Background()
	before, err := store.List(ctx, Query{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if before.AllTotal != 6 {
		t.Fatalf("baseline AllTotal=%d, want 6", before.AllTotal)
	}
	if _, err := mail.Deliver(ctx, sessioncollab.MailMessage{
		From: "sc_carol", To: "sc_bob", Body: "a brand new mail", At: store.now(),
	}); err != nil {
		t.Fatal(err)
	}
	after, err := store.List(ctx, Query{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if after.Total != 7 || after.AllTotal != 7 {
		t.Fatalf("after new mail Total=%d AllTotal=%d, want 7/7 (fresh data, never stale cache)", after.Total, after.AllTotal)
	}
}

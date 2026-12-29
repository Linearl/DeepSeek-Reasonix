package agent

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl2555 测量准备的验收：占用读数必须如实反映两处缓存的状态，而且统计口径被弄坏时要红。
// 两处缓存是进程级的，别的测试也在用，所以这里每个用例用自己的临时路径，按路径取读数、
// 按前后差值取计数，不清全局缓存。

func tl2555SaveSession(t testing.TB, path string, contents ...string) {
	t.Helper()
	s := NewSession("sys")
	for _, content := range contents {
		s.Add(provider.Message{Role: provider.RoleUser, Content: content})
	}
	if err := s.SaveSnapshot(path); err != nil {
		t.Fatalf("save snapshot: %v", err)
	}
}

// 按归一后的会话路径找重放缓存条目。重放缓存自己按事件日志路径记键，读数里的
// SessionPath 是统计入口把两边对上之后回填的——找不到就说明两边没对上。
func tl2555ReplayEntry(entries []ReplayEntryOccupancy, sessionPath string) (ReplayEntryOccupancy, bool) {
	for _, item := range entries {
		if item.SessionPath == sessionPath {
			return item, true
		}
	}
	return ReplayEntryOccupancy{}, false
}

// 同路径改写后，旧版本快照仍留在缓存里（现状行为，撤销策略是后续实施的事）。
// 读数必须把「同路径 2 个版本」如实报出来，并把命中与读盘分开计数。
// 对偶：若统计按完整缓存键而不是按路径分组，Versions 永远是 1，本用例红。
func TestTL2555SnapshotOccupancyCountsVersionsPerPathAndReuse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	key := sessionGraphCacheKey(path)

	before := ReadCacheOccupancy()
	tl2555SaveSession(t, path, strings.Repeat("v1 ", 500))
	if _, ok := LoadSessionContentSnapshot(path); !ok {
		t.Fatal("first load of v1")
	}
	if _, ok := LoadSessionContentSnapshot(path); !ok {
		t.Fatal("second load of v1")
	}
	after := ReadCacheOccupancy()
	p, ok := after.Snapshot.PerPath[key]
	if !ok || p.Versions != 1 {
		t.Fatalf("one version expected after loading v1 twice: %+v (present=%v)", p, ok)
	}
	if p.EstimatedBytes < 1500 {
		t.Fatalf("estimated bytes below the body length: %d", p.EstimatedBytes)
	}
	if got := after.Snapshot.Hits - before.Snapshot.Hits; got != 1 {
		t.Fatalf("hits delta = %d, want 1 (the second load must be served from cache)", got)
	}
	if got := after.Snapshot.Loads - before.Snapshot.Loads; got != 1 {
		t.Fatalf("loads delta = %d, want 1 (only the first load may parse the file)", got)
	}
	if p.Fallback {
		t.Fatal("a session with a content identity must not be counted under the size:mtime fallback key")
	}

	// 改写同一路径：内容身份变了，缓存键跟着变，旧版本并不会被撤掉。
	tl2555SaveSession(t, path, strings.Repeat("v1 ", 500), strings.Repeat("v2 ", 2000))
	if _, ok := LoadSessionContentSnapshot(path); !ok {
		t.Fatal("load of v2")
	}
	after = ReadCacheOccupancy()
	p, ok = after.Snapshot.PerPath[key]
	if !ok || p.Versions != 2 {
		t.Fatalf("two versions expected after the rewrite: %+v (present=%v)", p, ok)
	}
	if got := after.Snapshot.StaleVersions - before.Snapshot.StaleVersions; got != 1 {
		t.Fatalf("stale version delta = %d, want 1", got)
	}
	if after.Snapshot.MaxVersions < 2 || sessionGraphCacheKey(after.Snapshot.MaxVersionsPath) != key {
		t.Fatalf("the rewritten path must be the one with the most versions: max=%d path=%q", after.Snapshot.MaxVersions, after.Snapshot.MaxVersionsPath)
	}

	// 显式失效后这一路径一条都不剩。
	invalidateContentSnapshotCache(path)
	after = ReadCacheOccupancy()
	if p, ok := after.Snapshot.PerPath[key]; ok {
		t.Fatalf("entries survived invalidateContentSnapshotCache: %+v", p)
	}
}

// 快照缓存键有三种形态，读数要分得清「有内容身份」和「没有身份、只能按大小与修改时间记」。
func TestTL2555SnapshotKeyKindsAreClassified(t *testing.T) {
	cases := []struct {
		key  string
		path string
		kind snapshotKeyKind
	}{
		{`C:\a\b.jsonl|0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef`, `C:\a\b.jsonl`, snapshotKeyIdentity},
		{`C:\a\b.jsonl|4096|1798500000000000000`, `C:\a\b.jsonl`, snapshotKeyFallback},
		{`C:\a\b.jsonl|?`, `C:\a\b.jsonl`, snapshotKeyUnknown},
	}
	for _, tc := range cases {
		path, kind := splitSnapshotCacheKey(tc.key)
		if path != tc.path || kind != tc.kind {
			t.Fatalf("splitSnapshotCacheKey(%q) = (%q, %d), want (%q, %d)", tc.key, path, kind, tc.path, tc.kind)
		}
	}
	// 读数里的 Fallback 必须与键的真实形态一致，不能凭猜。
	path := filepath.Join(t.TempDir(), "session.jsonl")
	tl2555SaveSession(t, path, "body")
	if _, ok := LoadSessionContentSnapshot(path); !ok {
		t.Fatal("load")
	}
	_, kind := splitSnapshotCacheKey(contentSnapshotCacheKey(path))
	p, ok := ReadCacheOccupancy().Snapshot.PerPath[sessionGraphCacheKey(path)]
	if !ok || p.Fallback != (kind == snapshotKeyFallback) {
		t.Fatalf("fallback flag disagrees with the key: key=%q kind=%d reading=%+v", contentSnapshotCacheKey(path), kind, p)
	}
}

// 同一路径的正文被快照缓存和重放缓存各存一份：两处要各报各的占用，重复部分单列，
// 联合口径只计一次。对偶：若共享统计漏掉了这条路径（路径归一不一致或查找写错），
// shared 为空，本用例红。
func TestTL2555SharedTranscriptCountedOnce(t *testing.T) {
	dir := t.TempDir()
	path := tl2169WriteSchema1Log(t, dir, 24, 0, 300)
	key := sessionGraphCacheKey(path)

	if _, ok := LoadSessionContentSnapshot(path); !ok {
		t.Fatal("snapshot load")
	}
	if _, err := tl2169DecodeTranscript(t, path, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("replay load: %v", err)
	}
	occ := ReadCacheOccupancy()

	snap, ok := occ.Snapshot.PerPath[key]
	if !ok || snap.EstimatedBytes <= 0 {
		t.Fatalf("snapshot side missing: %+v", snap)
	}
	replay, ok := tl2555ReplayEntry(occ.Replay.PerEntry, key)
	if !ok || replay.EstimatedBytes <= 0 {
		t.Fatalf("replay side missing: %+v", replay)
	}
	if replay.AccountedBytes <= 0 || replay.Messages != 24 {
		t.Fatalf("replay entry reading: %+v", replay)
	}
	if occ.Replay.AccountedBytes < replay.AccountedBytes {
		t.Fatalf("cache-wide accounted bytes %d below one entry's %d", occ.Replay.AccountedBytes, replay.AccountedBytes)
	}
	want := min(snap.EstimatedBytes, replay.EstimatedBytes)
	if got := occ.Shared.PerPath[key]; got != want || got <= 0 {
		t.Fatalf("shared bytes for the path = %d, want the smaller side %d (snapshot %d, replay %d)", got, want, snap.EstimatedBytes, replay.EstimatedBytes)
	}
	if got, want := occ.UniqueEstimatedBytes, occ.Snapshot.EstimatedBytes+occ.Replay.EstimatedBytes-occ.Shared.EstimatedBytes; got != want {
		t.Fatalf("unique = %d, want %d", got, want)
	}
	if occ.Shared.EstimatedBytes < want {
		t.Fatalf("cache-wide shared bytes %d below this path's %d", occ.Shared.EstimatedBytes, want)
	}
}

// 估算是下界：正文、工具参数、读取结果这些真正占地方的东西必须计入。
// 对偶：把 Content 或 ReadResult 从估算里拿掉，下界断言红。
func TestTL2555ApproxTranscriptBytesIsALowerBound(t *testing.T) {
	if got := approxTranscriptBytes(nil); got != 0 {
		t.Fatalf("nil transcript estimated at %d bytes", got)
	}
	body := strings.Repeat("x", 4096)
	plain := approxTranscriptBytes([]provider.Message{{Role: provider.RoleUser, Content: body}})
	if plain < int64(len(body))+messageStructBytes {
		t.Fatalf("a message with a %d-byte body estimated at %d bytes", len(body), plain)
	}
	args := strings.Repeat("a", 512)
	result := strings.Repeat("r", 2048)
	rich := approxTranscriptBytes([]provider.Message{{
		Role:       provider.RoleAssistant,
		Content:    body,
		ToolCalls:  []provider.ToolCall{{ID: "call_1", Name: "read", Arguments: args}},
		ReadResult: json.RawMessage(result),
	}})
	if rich < plain+int64(len(args)+len(result)) {
		t.Fatalf("tool arguments and read result not counted: rich=%d plain=%d", rich, plain)
	}
}

// 合成长会话上的读数样例：报告里要引用「单条正文估算字节」与「账面字节」的比例，
// 这里固定一组小规模样本把读数打出来，后续换成脱敏长会话时沿用同一入口。
func TestTL2555OccupancyReadingOnSyntheticTranscript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.jsonl")
	contents := make([]string, 400)
	for i := range contents {
		contents[i] = strings.Repeat("测", 300) // 每条约 900 字节 UTF-8
	}
	tl2555SaveSession(t, path, contents...)
	if _, ok := LoadSessionContentSnapshot(path); !ok {
		t.Fatal("snapshot load")
	}
	if _, err := tl2169DecodeTranscript(t, path, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("replay load: %v", err)
	}
	occ := ReadCacheOccupancy()
	key := sessionGraphCacheKey(path)
	snap := occ.Snapshot.PerPath[key]
	replay, _ := tl2555ReplayEntry(occ.Replay.PerEntry, key)
	// 正文 400 条之外还有一条系统提示。
	if snap.Versions != 1 || replay.Messages != len(contents)+1 {
		t.Fatalf("readings incomplete: snapshot=%+v replay=%+v", snap, replay)
	}
	t.Logf("tl2555 synthetic transcript: messages=%d snapshot_estimated=%d replay_estimated=%d replay_accounted=%d shared=%d",
		len(contents), snap.EstimatedBytes, replay.EstimatedBytes, replay.AccountedBytes, occ.Shared.PerPath[key])
}

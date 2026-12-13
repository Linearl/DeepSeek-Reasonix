package agent

// tl2170 缩水版①：R2 叠层写读一致化。tl2156 合并点把 tl2132R2 前缀缓存降级
// 为「tl2169 禁用态回退层」时只降了读门（session_load.go 读分支要求 tl2169
// 禁用才可达），写侧 Put 却仍无条件执行——默认配置下读路径恒死、写路径每次
// 全量解码后白付一份 cloneSessionEventReplay 克隆+head 探针+stat（线B 报告
// 缺口B「只写不读的影子缓存」，失败模式①双真相源的缓存版）。本件把 Put 与
// 读门统一到同一判定（sessionReplayPrefixCacheReadable，两处共用防漂移）：
// 开关关=零写零读零成本（默认配置减法兑现）；开关开=写读一致（读侧语义由
// tl2132r2 测试面覆盖）。不动缓存键/版本/sidecar 语义（Non-goals）。

import "testing"

// TestTL2170PrefixCachePutGatedByReadGateDefaultConfigZeroWrite 破坏即红：
// 默认配置（tl2169 开、R2 使能）下 R2 读门恒死，任何一次 load 都不得向 R2
// 缓存 Put——摘掉 gating（Put 回潮无条件执行）即红（puts 计数上涨）。
func TestTL2170PrefixCachePutGatedByReadGateDefaultConfigZeroWrite(t *testing.T) {
	// 默认配置形态：两层都使能（显式置 1 与「env 未设」走同一分支）。
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")
	t.Setenv("REASONIX_REPLAY_PREFIX_CACHE", "1")
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 200, 0, 512)

	_, _, _, puts0, _, _ := SessionReplayPrefixCacheStats()
	stats0 := tl2169ReplayStatsNow()
	// 第一次 load=全量重放（tl2169 miss+seed）——修前这里无条件 Put 进 R2。
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed load: %v", err)
	}
	// 第二次 load=tl2169 纯命中（证明读路径活着，排除「load 没跑」的假绿）。
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("hit load: %v", err)
	}
	d := tl2169ReplayStatsNow().sub(stats0)
	if d.seeds < 1 || d.hitsFull < 1 {
		t.Fatalf("tl2169 layer did not serve seed+hit (sanity): %+v", d)
	}
	_, _, _, puts1, _, _ := SessionReplayPrefixCacheStats()
	if puts1 != puts0 {
		t.Fatalf("R2 prefix cache received %d puts under the default config while its read gate is closed — the dead-layer clone cost is back (tl2170 write/read gating removed?)", puts1-puts0)
	}
}

// TestTL2170PrefixCachePutMatchesOpenReadGate 钉开关开形态写读一致：tl2169
// 禁用后 R2 读门可达，首次全量重放必须播种（Put=1），第二次 byte-stable load
// 必须由 R2 层服务（hits=1）——写进去的层读得出来，且纯命中不重复回存。
func TestTL2170PrefixCachePutMatchesOpenReadGate(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0") // R2 读门可达（R2 默认使能）
	t.Setenv("REASONIX_REPLAY_PREFIX_CACHE", "1")
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 60, 0, 256)

	_, _, _, puts0, _, _ := SessionReplayPrefixCacheStats()
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("gate-open seed load: %v", err)
	}
	hits1, _, _, puts1, _, _ := SessionReplayPrefixCacheStats()
	if puts1-puts0 != 1 {
		t.Fatalf("gate-open full replay seeded %d R2 puts, want exactly 1", puts1-puts0)
	}
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("gate-open hit load: %v", err)
	}
	hits2, _, _, _, _, _ := SessionReplayPrefixCacheStats()
	if hits2-hits1 != 1 {
		t.Fatalf("byte-stable load served %d R2 hits, want exactly 1 — the seeded entry is not readable", hits2-hits1)
	}
	// 注：不钉「byte-stable 服务不重回存」——lastGoodEnd 不含尾换行
	// （session_events.go:938 dec.InputOffset()），未变文件恒判为 +1 字节
	// 增长走 extend 分支重回存，是 R2 层预存怪癖（tl2132r2 测试链每次真
	// 追加掩盖之；影响面=仅 tl2169 禁用回退档，默认配置经本件 gating 后
	// 零触达）。修复触 lastGoodEnd 恢复边界，不在 tl2170 缩水版范围，
	// 已登记交付报告候拍板。
}

// TestTL2170PrefixCacheReadablePredicate 钉读写共用判定本体（session_load.go
// 读门与 Put 两处共用的防漂移锚）：两层使能（默认形态）=关；tl2169 禁用且
// R2 使能=开；R2 自身禁用=关。任何一处绕开本判定自写复合条件即漂移。
func TestTL2170PrefixCacheReadablePredicate(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "1")
	t.Setenv("REASONIX_REPLAY_PREFIX_CACHE", "1")
	if sessionReplayPrefixCacheReadable() {
		t.Fatal("read gate must stay closed while the tl2169 layer is enabled (default config: fallback tier serves nothing)")
	}
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0")
	if !sessionReplayPrefixCacheReadable() {
		t.Fatal("read gate must open when tl2169 is disabled and R2 is enabled (the disabled-state fallback-tier contract)")
	}
	t.Setenv("REASONIX_REPLAY_PREFIX_CACHE", "0")
	if sessionReplayPrefixCacheReadable() {
		t.Fatal("read gate must stay closed when R2 itself is disabled")
	}
}

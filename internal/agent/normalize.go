package agent

import "reasonix/internal/provider"

// NormalizeSession runs the persisted-history-safe repairs on a loaded
// conversation and is the agent-side entry point for making old, partially
// saved, or interrupted sessions replayable. It is a thin wrapper over
// provider.NormalizeSessionMessages, which shares assistant-turn repairs with
// the provider send path without applying wire-only cleanup such as dropping
// standalone tool messages.
//
// LoadSession calls this right after decoding so a session that was written by
// an older code version, or that was cut short mid-turn, is corrected in memory
// before anything reads it. The corrected messages are persisted lazily: the
// next Session.Save (naturally triggered by the following turn) rewrites the
// whole file with the repairs baked in, so the same stale-data bug is not
// re-repaired on every turn forever. A session that is only ever read (never
// appended to) stays unmodified on disk and is simply re-normalized on the next
// load — cheap, because the fast path returns the input slice unchanged.
//
// Well-formed histories are returned without allocating (see
// provider.NormalizeSessionMessages), so this is a no-op in both time and memory
// for the common case and cannot perturb a provider's prefix-cache key.
//
// Review checklist（tl1969，新增或修改 NormalizeSession / provider.NormalizeSessionMessages
// 的任何 repair 规则前必过三项，单处维护在此不双写）：
//  1. 幂等性证据：新规则必须满足 normalize(normalize(x)) == normalize(x)（第一遍改写消除
//     触发条件本身，或第二遍输出与第一遍逐字段相同）；不幂等会导致每次 load 改写 →
//     covered-prefix hash 漂移 → 投影持续失效。
//  2. 登记与对偶：在 internal/provider/normalize_repair_manifest_tl1969.go 登记新函数
//     及 repair-write 位点锚，并在 normalize_repair_manifest_tl1969_test.go 幂等表里配
//     至少一条会真触发（wantRewrite=true）的 fixture——门禁 TestNormalizeRepairManifestCensus
//     与 TestNormalizeRepairRulesAreIdempotent 未登记或未配用例即红。
//  3. 持久化边界：仅做对存盘历史安全的 repair（不得删孤儿 tool 消息或 LocalOnly 哨兵）；
//     wire-only 清理放 provider.NormalizeMessages，不进 NormalizeSession 闭包。
func NormalizeSession(msgs []provider.Message) []provider.Message {
	return provider.NormalizeSessionMessages(msgs)
}

// Package security holds in-repo security registries (SSOT) consumed by both
// Go tests and the scripts/ static gates (mjs parsers).
//
// TaintEntryFuncs（tl2210 P1，tl2202 §三 P1 提案落地）登记「远端污点可达、
// 现码带 DotDot path barrier 形态」的函数。scripts/check-taint-path-barriers.mjs
// 解析本表并逐函数校验：
//
//	函数体内存在 os.Stat/os.Open/os.OpenFile/os.Create/os.WriteFile/
//	os.MkdirAll/sql.Open sink，且至少一个 sink 实参标识符被
//	strings.Contains(x, "..") guard → 绿；
//	存在 sink 但没有任何 sink 实参被 guard → 红
//	（tl2169 形态：guard 挂派生 key 而 sink 用 logPath）。
//
// 登记纪律（误报控制，tl2202 §三 P1）：
//   - 只录「函数体现码带 DotDot barrier 形态」的函数（名称+形态双核对后录入）。
//     「告警落点全集」不录——其中 jsonstore.go 等走 filepath.Rel 校验/重构形态，
//     录入会使门禁首跑即对 CodeQL 已判 closed 的函数报红（假红）。
//   - 本地路径面（panel UI/本机配置；146 条 won't-fix 的教训）永不录入。
//   - 加注册=显式决策：key="文件路径:函数名"，value=立项依据（tl 号/告警号）
//     与 barrier 形态备注。
//   - filepath.Clean 型 sanitizer（CodeQL 认可、不在本门判据内）函数不得录入，
//     否则假红；如需登记先在 mjs 门脚本头注预登记豁免形态。
//   - guard 的退出性（分支是否 return）不在 mjs 机械判据内，语义终审仍归
//     CodeQL 重扫与包级 go test；本门把发现点从「下一轮 Release 扫描」左移到写时。
package security

// TaintEntryFuncs maps "file:FuncName" to the taint basis (tl/alert numbers)
// and barrier-shape note. Parsed by scripts/check-taint-path-barriers.mjs
// (tl2192 retired.go SSOT 形态复刻：Go 源码内 SSOT，Go 测试可同钉，mjs 解析).
var TaintEntryFuncs = map[string]string{
	"internal/agent/session_replay_cache.go:replaySessionEventLogForRead":       "tl2176（go/path-injection 复发批）：logPath 派生自远端可控 session 路径，os.Stat 前置 DotDot barrier（tl2169 只 guard 派生 key 的反例已修）",
	"internal/agent/session_replay_cache.go:replayFullAndMaybeSeed":             "tl2176：logPath 前置 DotDot barrier，tail 种子 os.Stat 下游",
	"internal/agent/session_replay_prefix_cache.go:sessionReplayPrefixCachePut": "tl2052 系：logPath 前置 DotDot barrier，os.Stat/head-probe sink 下游",
	"internal/agent/session_replay_prefix_cache.go:cachedSessionReplayResult":   "tl2052 系：logPath 前置 DotDot barrier，os.Stat/head-probe/tail-replay sink 下游",
	"internal/agent/session_events.go:replaySessionEventLogTailWithContext":     "tl2052 系：path 前置 DotDot barrier，os.Open sink 下游",
	"internal/agent/session_events.go:readSessionEventLogBytesAt":               "tl2021 系：logPath 前置 DotDot barrier，os.Open sink 下游（prefix-cache Put/head 探针共用）",
	"internal/agent/session_eventlog_writer.go:readSessionEventLogHeader":       "tl2021 #348：派生 log path feeds os.Open，DotDot barrier 前置",
	"internal/agent/session_load_cache.go:cachedSessionLoadResult":              "tl2021 #349：派生 logPath feeds os.Stat，DotDot barrier 前置",
	"internal/agent/session_checkpoint_drift.go:detectSessionCheckpointDrift":   "tl2052 #353/#354：sessionPath（恢复面板 WinnerPath 前端可达）与其派生 logPath 双 DotDot barrier，全部 IO 面下游",
	"internal/tasklist/db.go:Open":                                              "tl1999 #342：db override 模型可控，os.Stat/sql.Open 前置 DotDot barrier（HasSuffix .db 非认可 barrier，勿删 Contains guard）",
	"internal/tool/builtin/recall.go:deliverRecallFile":                         "tl2021 #350/#351：dir 派生自远端污点 session 临时根，os.MkdirAll/os.WriteFile 下游，guard dir 断污点（Join 产物 path 无独立 guard——机械判据「至少一个 sink 实参被 guard」放行，CodeQL 语义终审）",
}

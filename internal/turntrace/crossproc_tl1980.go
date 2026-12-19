package turntrace

// crossproc_tl1980.go — tl1980 观测基建二期模块 3（跨进程 span）的行产出原语：
//
//   - SpanNote：非流水线传输 span（serve-send / serve-recv，desktop→serve
//     HTTP 跳）的 begin/end 行。行形态与五环节 span 同构（同一 msg、同一
//     字段族，deltas 恒 0——传输跳不携带增量），聚合脚本按 span 名区分。
//     频率纪律：每个 POST 恰两行（begin 在 Do 前、end 在 Do 后），用户动作
//     节奏，有界。
//   - Link：跨身份关联一行（子代理派发 parent↔childRef；未来 req↔turn 若
//     侧可取亦走此形态）。trace_id=child、parent=父身份、relation=关系枚举。
//
// 红线不变：两原语只携带 id/计数/毫秒/状态枚举，不携带任何正文、URL、
// 路径（docs/OBSERVABILITY_LOG_SCHEMA.md 钉死）。

import "log/slog"

// crossProcSpans 是传输 span 的名字枚举（desktop 侧 client 出站、serve 侧
// 入站；与 STAGES 互斥——脚本侧 HOP_SPANS 同名单）。
var crossProcSpans = map[string]bool{
	"serve-send": true,
	"serve-recv": true,
}

// IsValidCrossProcSpan 报告 span 名是否是传输 span（脚本枚举一致性的
// Go 侧判据）。
func IsValidCrossProcSpan(name string) bool { return crossProcSpans[name] }

// SpanNote 落一条传输 span 的 begin/end 行。status 仅 end 行携带且非空时
// 出现（ok / err / err-<class>）；begin 传空。traceID 为空或 phase 非法
// 时静默返回——观测原语绝不惊扰主路径。
func SpanNote(span, traceID, phase string, durMs int64, status string) {
	if traceID == "" || !crossProcSpans[span] {
		return
	}
	if phase != "begin" && phase != "end" {
		return
	}
	args := []any{
		"feature", "turn-trace",
		"trace_id", traceID,
		"span", span,
		"phase", phase,
		"dur_ms", durMs,
		"deltas", int64(0), // 与五环节行同构（脚本解析共用 deltas 校验）
	}
	if phase == "end" && status != "" {
		args = append(args, "status", status)
	}
	slog.Info("desktop: turn trace span", args...)
}

// Link 落一条跨身份关联行。relation 枚举：subagent（子代理派发）。
// parent 允许为空（顶层派发以空串呈现，保持「父未知」的诚实形态而非
// 伪造占位）。
func Link(relation, parent, child string) {
	if relation == "" || child == "" {
		return
	}
	slog.Info("desktop: turn trace link",
		"feature", "turn-trace",
		"trace_id", child,
		"relation", relation,
		"parent", parent,
	)
}

package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// 任务 1011：会话健康检查（只读）。tl1280：schema-2 写路径慢车道删除后，本文件
// 收敛为「schema-1 会话的只读体检」——schema-2 判据（head_lag /
// watermark_lag / projection_overflow 的 schema-2 重放分支）随慢车道一并退役，
// 剩下的判据仍服务于 self-heal 面板与 control 层的压缩连败提示。

// 会话健康判据代码。前端与修复记录按原样引用，不翻译。
const (
	// HealthProjectionOverflow：投影估算 token ≥ 模型窗口的
	// projectionOverflowRatio。现场（20261019 ai-passport）：2.13M / 1M。
	HealthProjectionOverflow = "projection_overflow"
	// HealthCompactFailStreak：运行中压缩连败次数（进程内读数，由调用方注入，
	// 磁盘上的历史检查无法得知本次进程的连败状态）。
	HealthCompactFailStreak = "compact_fail_streak"
	// HealthLoadTimeout：日志重放超过预算仍未完成——降级加载是它的自愈方向。
	HealthLoadTimeout = "load_timeout"
)

const (
	// projectionOverflowRatio is how close the estimated projection must sit
	// to the window before the session counts as overflowing. Below the ratio
	// a large-but-fitting transcript is the user's own choice, not a fault.
	projectionOverflowRatio = 0.95
	// HealthProjectionOverflowRatio exports projectionOverflowRatio for host/
	// control Diet verdict observability logs (tl1938, SSOT).
	HealthProjectionOverflowRatio = projectionOverflowRatio
	// defaultHealthWindowTokens backs callers that do not know the bound
	// model's window (startup scan before any provider round-trip).
	defaultHealthWindowTokens = 1_000_000
	// DefaultHealthLoadTimeout bounds the read-only replay inside a health
	// check. A full replay of a healthy large session lands in seconds; a
	// timeout is itself the load_timeout reading.
	DefaultHealthLoadTimeout = 45 * time.Second
	// compactFailStreakThreshold is the consecutive-failure count at which the
	// running-session path asks for the projection diet (剥图+折叠).
	compactFailStreakThreshold = 2
)

// SessionHealthIssue is one failed criterion with its readings. Detail carries
// key=value pairs (the same convention task 1010 notices use) so the GUI and
// the repair log quote identical numbers.
type SessionHealthIssue struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
	// SuggestedAction names the self-heal step that fixes it: hydrate or
	// diet (剥图+折叠). Empty = observation only.
	SuggestedAction string `json:"suggested_action,omitempty"`
}

// Token sources for the projection-overflow criterion (tl1506). The GUI and
// the repair log quote them alongside the reading so "which caliber decided"
// is always on the record.
const (
	// HealthTokenSourceUsageActual: the criterion read the trusted
	// provider-measured context size injected by the host (tl1183 anchor).
	HealthTokenSourceUsageActual = "usage_actual"
	// HealthTokenSourceUsageActualBaseline (tl2015): the guarded current-view
	// pricing (observedContextTokens) was refused — after a restart the
	// restored projection can serve a view smaller than the anchor's measured
	// one (a fold landed near shutdown, or the degraded tail view), and the
	// delta term may not re-add the folded prefix — so the criterion rides the
	// anchor's OWN provider-measured request price (the last actually-served
	// view, prompt+completion) instead of falling back to the estimate. Still
	// a provider measurement, still wins over the estimate (tl1506 有实账按实账判).
	HealthTokenSourceUsageActualBaseline = "usage_actual_baseline"
	// HealthTokenSourceProjectionEstimate: no trusted actual exists (fresh
	// process, closed session); the criterion fell back to the local
	// pricing-caliber projection estimate.
	HealthTokenSourceProjectionEstimate = "projection_estimate"
	// estimateDisqualificationDeviation (tl2015 验收③): when a trusted actual
	// coexists with the local estimate and the two diverge by more than this
	// fraction of the actual, the estimate is barred as a cut basis — the
	// 20261204 15:29 scene priced the same session 1,216,484 (estimate) vs
	// ~756k (actual), a ~60% overestimate that alone drove a destructive diet.
	estimateDisqualificationDeviation = 0.30
)

// SessionHealthReport is the full read-only verdict for one session file.
type SessionHealthReport struct {
	Path    string               `json:"path"`
	Healthy bool                 `json:"healthy"`
	Issues  []SessionHealthIssue `json:"issues,omitempty"`
	// ProjectionTokens is the criterion reading the overflow verdict used:
	// the trusted usage actual when the host injected one, otherwise the
	// pricing-caliber projection estimate (tl1506). WindowTokens is the
	// bound it is judged against.
	ProjectionTokens int `json:"projection_tokens,omitempty"`
	WindowTokens     int `json:"window_tokens,omitempty"`
	// ActualContextTokens and EstimatedProjectionTokens (tl1938) record both
	// candidate readings alongside ProjectionTokens so Diet verdict logs always
	// carry the three-value tuple (actual / estimate / window).
	ActualContextTokens       int `json:"actual_context_tokens,omitempty"`
	EstimatedProjectionTokens int `json:"estimated_projection_tokens,omitempty"`
	// TokenSource names which caliber produced ProjectionTokens
	// (HealthTokenSourceUsageActual / HealthTokenSourceUsageActualBaseline /
	// HealthTokenSourceProjectionEstimate).
	TokenSource string `json:"token_source,omitempty"`
	// EstimateDisqualifiedForCut (tl2015 验收③): a trusted actual coexists
	// with the local estimate and the estimate deviates more than
	// estimateDisqualificationDeviation (30%) from it — the estimate must not
	// decide a destructive cut for this session (宁可少裁不错裁); the verdict
	// rides the actual and the diet's estimate pre-gate stays conservative.
	EstimateDisqualifiedForCut bool `json:"estimate_disqualified_for_cut,omitempty"`
	// CompactFailStreak echoes the injected reading so callers can quote it.
	CompactFailStreak int `json:"compact_fail_streak,omitempty"`
}

// HealthInspectOptions carries the readings a disk-only check cannot derive.
type HealthInspectOptions struct {
	// CompactFailStreak is the live in-process consecutive compaction-failure
	// count; negative or zero skips the criterion.
	CompactFailStreak int
	// WindowTokens is the destination model's context window; <=0 uses
	// defaultHealthWindowTokens.
	WindowTokens int
	// LoadTimeout bounds the replay; <=0 uses DefaultHealthLoadTimeout.
	LoadTimeout time.Duration
	// ActualContextTokens is the trusted provider-measured context size of the
	// current view (任务 1183 anchor: last sampling request's real prompt plus
	// completion plus calibrated delta; injected by hosts holding a live agent
	// via Agent.TrustedObservedContextTokens). tl1506 用户终裁（20261109）：
	// 超窗判据有实账按实账判；<=0 = 无实账，判据退回计价口径估算
	// （estimateProjectionTokens，已按 1025 分辨率折算图片）。注入方必须保证
	// 只传可信实账（非 Estimated/Unknown 重建值）——信任闸在
	// observedContextTokens，本层不再复检。
	ActualContextTokens int
	// ActualContextTokensSource (tl2015) names the caliber the injected actual
	// came from: empty = HealthTokenSourceUsageActual (the guarded current-view
	// pricing), or HealthTokenSourceUsageActualBaseline when the host injected
	// the anchor's own served-request price (restart leg, guarded pricing
	// refused). Purely diagnostic — it flows into SessionHealthReport.TokenSource
	// so the diet verdict log shows which leg decided.
	ActualContextTokensSource string
}

// InspectSessionHealth runs the read-only criteria against one session file.
// It never writes. tl1280: a schema-1 / bare-.jsonl session is the only shape
// with criteria anymore — the schema-2 head/watermark criteria left with the slow
// lane, so a sealed schema-2 log now reports healthy with no criterion
// (the migration tool owns its remediation).
//
// tl1506: the projection-overflow criterion reads the trusted usage actual
// (opts.ActualContextTokens) when the host injected one, and only otherwise
// falls back to the local pricing-caliber estimate — see
// healthProjectionCriterionTokens.
func InspectSessionHealth(path string, opts HealthInspectOptions) SessionHealthReport {
	return InspectSessionHealthContext(context.Background(), path, opts)
}

// InspectSessionHealthContext is InspectSessionHealth with a caller-owned
// cancellation for the replay.
func InspectSessionHealthContext(ctx context.Context, path string, opts HealthInspectOptions) SessionHealthReport {
	_ = ctx // Preserve the existing health replay's background context.
	return (*StartupReads)(nil).InspectSessionHealth(path, opts)
}

func (b *StartupReads) InspectSessionHealth(path string, opts HealthInspectOptions) SessionHealthReport {
	report := SessionHealthReport{Path: path, Healthy: true}
	if path == "" {
		report.Issues = append(report.Issues, SessionHealthIssue{Code: HealthLoadTimeout, Detail: "path=empty"})
		report.Healthy = false
		return report
	}
	window := opts.WindowTokens
	if window <= 0 {
		window = defaultHealthWindowTokens
	}
	report.WindowTokens = window
	report.CompactFailStreak = opts.CompactFailStreak

	probe, err := probeSessionEventLog(path)
	if err != nil {
		report.Healthy = false
		report.Issues = append(report.Issues, SessionHealthIssue{
			Code:   HealthLoadTimeout,
			Detail: fmt.Sprintf("probe_error=%v", err),
		})
		return report
	}
	if probe.schema2 {
		// tl1280: sealed schema-2 logs no longer carry a health criterion —
		// the migration tool owns their remediation.
		return report
	}

	start := time.Now()
	msgs, _, _, err := b.loadMessages(path, defaultSessionReplayLimits, nil)
	if b != nil {
		b.loads++
		b.loadTime += time.Since(start)
	}
	if err != nil {
		report.Healthy = false
		report.Issues = append(report.Issues, SessionHealthIssue{
			Code:            HealthLoadTimeout,
			Detail:          fmt.Sprintf("load_error=%v", err),
			SuggestedAction: "degraded_load",
		})
		return report
	}

	// tl2107: the replay hands back the FULL canonical transcript — folds never
	// rewrite canonical, so the folded old originals all sit in msgs and pricing
	// them raw re-bills history the wire never sends again (20261208 field:
	// an 86K served view estimated at 11.97M = 139×, a false projection_over).
	// The estimate therefore prices the served plane when a validated context
	// sidecar proves one exists; see healthProjectionEstimateReadout.
	readout := healthProjectionEstimateReadout(path, msgs)
	estimatedTokens := readout.tokens
	tokens, tokenSource := healthProjectionCriterionTokensWithEstimate(estimatedTokens, opts)
	report.ActualContextTokens = opts.ActualContextTokens
	report.EstimatedProjectionTokens = estimatedTokens
	report.ProjectionTokens = tokens
	report.TokenSource = tokenSource
	// tl2015 验收③: with a trusted actual on the record, an estimate that
	// diverges >30% from it is disqualified as a cut basis — the verdict and
	// the diet decision must quote the actual, and the divergence is reported
	// so the verdict log can show why the estimate was not trusted.
	if opts.ActualContextTokens > 0 && estimatedTokens > 0 {
		deviation := estimatedTokens - opts.ActualContextTokens
		if deviation < 0 {
			deviation = -deviation
		}
		report.EstimateDisqualifiedForCut = float64(deviation) > estimateDisqualificationDeviation*float64(opts.ActualContextTokens)
	}
	if float64(tokens) >= float64(window)*projectionOverflowRatio {
		// tl2107: images_bytes and estimate_view ride the same plane the token
		// reading used, so the Detail's key=value tuple never mixes calibers
		// (view tokens vs canonical image bytes would misread the strip_images
		// remedy). covered_count names the sidecar coverage when the projected
		// view decided.
		detail := fmt.Sprintf("projection_tokens=%d window_tokens=%d ratio>=%.2f images_bytes=%d tokens_source=%s estimate_view=%s",
			tokens, window, projectionOverflowRatio, readout.imageBytes, tokenSource, readout.view)
		if readout.view == estimateViewProjection {
			detail += fmt.Sprintf(" covered_count=%d", readout.coveredCount)
		}
		report.Healthy = false
		report.Issues = append(report.Issues, SessionHealthIssue{
			Code:            HealthProjectionOverflow,
			Detail:          detail,
			SuggestedAction: "diet",
		})
	}

	if opts.CompactFailStreak >= compactFailStreakThreshold {
		report.Healthy = false
		report.Issues = append(report.Issues, SessionHealthIssue{
			Code:            HealthCompactFailStreak,
			Detail:          fmt.Sprintf("streak=%d threshold=%d", opts.CompactFailStreak, compactFailStreakThreshold),
			SuggestedAction: "diet",
		})
	}
	_ = store.SessionEventLog
	return report
}

// healthProjectionCriterionTokens is the tl1506 three-segment criterion
// selector: a trusted provider-measured actual wins outright; only its absence
// falls back to the local projection estimate. The source label rides along so
// the issue detail, the report and the repair log quote the same caliber
// (tl2015: the host may narrow the leg — usage_actual vs usage_actual_baseline
// — via ActualContextTokensSource).
func healthProjectionCriterionTokens(msgs []provider.Message, opts HealthInspectOptions) (int, string) {
	if opts.ActualContextTokens > 0 {
		if opts.ActualContextTokensSource != "" {
			return opts.ActualContextTokens, opts.ActualContextTokensSource
		}
		return opts.ActualContextTokens, HealthTokenSourceUsageActual
	}
	return estimateProjectionTokens(msgs), HealthTokenSourceProjectionEstimate
}

func healthProjectionCriterionTokensWithEstimate(estimatedTokens int, opts HealthInspectOptions) (int, string) {
	if opts.ActualContextTokens > 0 {
		if opts.ActualContextTokensSource != "" {
			return opts.ActualContextTokens, opts.ActualContextTokensSource
		}
		return opts.ActualContextTokens, HealthTokenSourceUsageActual
	}
	return estimatedTokens, HealthTokenSourceProjectionEstimate
}

// tl2107 estimate-view provenance labels: which message plane the health
// estimate priced. canonical = the full transcript replay (the historical
// behavior); projection = the served view assembled from a validated context
// sidecar (projection body + canonical[CoveredCount:], the modelVisibleFromProjection
// splice the wire actually sends).
const (
	estimateViewCanonical  = "canonical"
	estimateViewProjection = "projection"
)

// healthEstimateReadout is one health-estimate reading: the token price and the
// embedded-image wire bytes of the SAME message plane, plus which plane decided.
type healthEstimateReadout struct {
	tokens       int
	imageBytes   int
	view         string
	coveredCount int
}

// healthProjectionEstimateReadout prices the plane the overflow criterion must
// judge: the provider-visible served view, not the canonical storage.
//
// tl2107 现场（20261208 feedback-20261208-062851，三缺口之②）：冷启动
// InspectSessionHealth 对 loadSessionMessages 的文件全量重放按未折形态计价。
// 折叠从不改写 canonical——已折叠（compacted/folded）的旧原文只存在于
// canonical 与投影侧车的 covered 前缀指纹里，线上视图是「投影 body +
// canonical[CoveredCount:]」（modelVisibleMessages 发请求用的同一拼接）。
// 旧读数把 covered 段按原文再算一遍：86K 实际视图被估 11.97M=139×，
// 误报 projection_over（误判超窗 → 不必要的压力压缩/降级视图提示）。
//
// 修复纪律：复用现有折叠真相源（.context.json sidecar）与既有校验单一逻辑源
// projectionInvalidReason（tl1651），不新造第二份折叠标记（双真相源失败模式①）。
// 校验不过（stale/legacy 无哈希/pinned 失配/篡改/缺失）fail-closed 退回
// canonical 全量计价 = 修前行为，真超窗会话的保护面零削弱。只读：不走
// LoadProjectionSidecar 的迁移道（legacy/load-repair/UTF-8/graft 迁移会改写
// sidecar，健康判据必须零写入）——未迁移形态的旧 sidecar 自然落 canonical
// 计价，与修前一致。sidecar 格式零变化（消费侧兼容）。
func healthProjectionEstimateReadout(path string, msgs []provider.Message) healthEstimateReadout {
	canonical := healthEstimateReadout{
		tokens:     estimateProjectionTokens(msgs),
		imageBytes: projectionImageBytes(msgs),
		view:       estimateViewCanonical,
	}
	st, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		return canonical
	}
	if reason := projectionInvalidReason(st, msgs); reason != projectionFailNone {
		return canonical
	}
	view := modelVisibleFromProjection(st.Projection, msgs)
	if len(view) == 0 {
		return canonical
	}
	return healthEstimateReadout{
		tokens:       estimateProjectionTokens(view),
		imageBytes:   projectionImageBytes(view),
		view:         estimateViewProjection,
		coveredCount: st.Projection.CoveredCount,
	}
}

// estimateProjectionTokens prices the transcript's provider-visible plane in
// window-comparable tokens: the static text estimator plus each image at its
// resolution-derived price (imageEstimateTokens, 任务 1025).
//
// 任务 1506（用户终裁 20261109 08:49，**推翻任务 1116 件 3-5d 的「判据宁高勿
// 低勿统一」裁决，记档**）：本函数此前把图片按 base64 长度 ÷4 计（1116 口径：
// 判据要保守上界），但该上界把大截图高估数倍——右栏显示 265.8K/1M 的含图会话
// 被判成超窗、打开即触发自愈 Diet（strip_images+fold），把可用的历史图片剥掉。
// 超窗判据现为三段口径：
//  1. 有实账（最后一次大模型调用的 usage 实账，任务 1183 锚
//     observedContextTokens，经 control 层注入 ActualContextTokens）⇒ 按实账判，
//     ≥ 窗口×projectionOverflowRatio 才触发 Diet；
//  2. 无实账 ⇒ 退回本估算，且图片改为 1025 分辨率计价口径（废 base64÷4），
//     与显示读数 ContextUsedTokens（context_usage.go）同族；
//  3. image_estimate.go 的不可读图兜底（byteCap/4 封顶价）保留——它是带上限
//     的计价兜底，不是本件废除的无界 len/4 判据（详见该常量注释）。
//
// 1010 的教训仍然有效：图片不得计零——分辨率计价下每个可读图片仍有
// floor 256、不可读图片有封顶 2048，超窗不会因图片"失明"而漏判；误判方向
// 由实账段兜住（有 provider 实账时估算器不再参与判定）。
//
// tl1955：此前文本部分错用内部字符普查 estimateMessagesTokens（1 rune = 1 token，
// 英文/代码虚高 2.65×~4×），与对比模型窗口的真实 token 口径失配，导致无
// ContextBaseline 时 355K 真实 tokens 被虚高算成 939K 并误触发重启 Diet。
// 现直接复用 coldShapeTokens(requestCalibrationShapeOf(...))：UTF-8 字节 ×
// fallbackTokPerChar(0.25)（英文 ~0.25 tok/B，中文 3B×0.25=0.75 tok/汉字）+
// imageEstimateTokensOf（真图按分辨率/2048 兜底，已剥离占位图按 0 计价，视频
// 同族计价），与 Agent.estimatedPromptTokens 冷态完全同源。
func estimateProjectionTokens(msgs []provider.Message) int {
	return coldShapeTokens(requestCalibrationShapeOf(provider.Request{Messages: msgs}))
}

// projectionImageBytes reports how many wire bytes the transcript's embedded
// data-URL images occupy — the number that decides whether stripping images
// alone can bring the projection back under the window. Already-stripped
// placeholders carry no embedded payload and are excluded so Diet does not
// report a no-op strip_images action.
func projectionImageBytes(msgs []provider.Message) int {
	n := 0
	for _, m := range msgs {
		if m.LocalOnly {
			continue
		}
		for _, img := range m.Images {
			if strings.HasPrefix(img, "data:") {
				n += len(img)
			}
		}
	}
	return n
}

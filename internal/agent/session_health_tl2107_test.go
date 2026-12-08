package agent

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl2107：冷启动投影估算虚高——loadSessionMessages 全量重放把已折叠旧原文按
// 未折形态重复计价（20261208 现场 feedback-20261208-062851：86K 实际视图被估
// 11.97M = 139×，误报 projection_over → 不必要的压力压缩/降级视图）。
//
// 机制：折叠从不改写 canonical，已折叠旧原文只存在于 canonical；线上实际发送
// 的是「投影 body + canonical[CoveredCount:]」（modelVisibleFromProjection 拼接）。
// 旧读数 InspectSessionHealth → estimateProjectionTokens(loadSessionMessages())
// 把 covered 段按原文再算一遍。
//
// 修复：估算读数对齐投影视图——复用 .context.json 投影真相源 + 既有校验单一
// 逻辑源 projectionInvalidReason（tl1651），fail-closed 回退 canonical。
//
// 验收矩阵（验收 3/4：破坏即红对偶 + 三形态互不回归）：
//  1. 绿面：已折叠+短投影会话（canonical 过线、投影视图远低于线）→ healthy，
//     估算=投影视图计价，sidecar 零写入（消费侧只读）；
//  2. 对偶① sidecar 哈希失效（篡改）→ fail-closed 回退 canonical → 仍报
//     overflow（对齐不放过真异常，护栏不削弱）；
//  3. 对偶② sidecar 缺失 → 同上（修前行为原样保留）；
//  4. 对偶③ 投影视图本身真超窗（短摘要 + 超长未覆盖尾）→ 视图口径下仍报
//     overflow（对齐不遮蔽真超窗，estimate_view=projection 留痕）；
//  5. 反假绿：夹具 canonical 计价必须 ≥ 修前触发线（fixture decay guard，
//     同 tl1955 legacyCaliber 形态——若估算器/夹具退化，测试响亮地红）。

// buildTL2107FoldedSession builds the incident shape: a ~330K-estimated-token
// English/code canonical (the tl1955 transcript family) whose served view is
// the digest + the last 10 messages (~2.6K tokens). Estimated inflated/actual
// ratio ≈ 127×, the field shape (11.97M/86K = 139×).
func buildTL2107FoldedSession() []provider.Message {
	codeBlock := strings.Repeat("func handleRequest(ctx context.Context, req *Request) error { return dispatch(ctx, req) }\n", 10)
	proseBlock := strings.Repeat("Investigated the context projection estimate and confirmed token calibration stays accurate. ", 10)
	msgs := []provider.Message{{Role: provider.RoleSystem, Content: "You are Reasonix, a coding agent."}}
	for i := 0; i < 700; i++ {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleUser, Content: proseBlock},
			provider.Message{Role: provider.RoleAssistant, Content: codeBlock},
		)
	}
	return msgs
}

// saveTL2107Sidecar publishes a valid v4 sidecar covering canonical[:coveredCount]
// with a [system, digest] projection body. An explicit prefixHash overrides the
// computed one (the tampered-hash dual face).
func saveTL2107Sidecar(t *testing.T, path string, canonical []provider.Message, coveredCount int, prefixHash string) []byte {
	t.Helper()
	if prefixHash == "" {
		prefixHash = coveredPrefixHash(canonical, coveredCount)
	}
	st := CompactionState{
		PromptCacheKey: promptCacheKey("ws", BranchID(path), "m"),
		Projection: ContextProjection{
			Messages: []provider.Message{
				{Role: provider.RoleSystem, Content: canonical[0].Content},
				formatSummaryMessage(SummaryKindFull, "Earlier work folded: tl2107 fixture digest"),
			},
			TranscriptVersion: 2,
			CoveredCount:      coveredCount,
			CoveredPrefixHash: prefixHash,
			PinnedContextHash: pinnedContextCoverageHash(canonical, coveredCount),
		},
	}
	if err := SaveCompactionState(path, st); err != nil {
		t.Fatalf("save sidecar: %v", err)
	}
	b, err := os.ReadFile(ContextStatePath(path))
	if err != nil {
		t.Fatalf("read back sidecar: %v", err)
	}
	return b
}

// tl2107ViewEstimate recomputes the served view the same way the criterion's
// helper does, so the green face can pin the readout to an independently
// derived number instead of trusting the implementation.
func tl2107ViewEstimate(t *testing.T, path string, canonical []provider.Message) (int, int) {
	t.Helper()
	st, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("sidecar reload: ok=%v err=%v", ok, err)
	}
	if reason := projectionInvalidReason(st, canonical); reason != projectionFailNone {
		t.Fatalf("fixture sidecar must validate: reason=%q", reason)
	}
	view := modelVisibleFromProjection(st.Projection, canonical)
	if len(view) == 0 {
		t.Fatal("fixture view collapsed to empty")
	}
	return estimateProjectionTokens(view), len(st.Projection.Messages)
}

// 验收 1（绿面/破坏即红的红面对偶）：已折叠 + 短投影会话冷启动估算必须落在
// 投影视图口径，不得把 covered 旧原文重复计价报 projection_over。
func TestTl2107FoldedSessionColdStartEstimateMatchesServedView(t *testing.T) {
	const window = 100_000
	canonical := buildTL2107FoldedSession()

	// 反假绿：canonical 计价（修前读数）必须 ≥ 触发线——夹具若退化到不再
	// 复现「139× 误报」形态，本测试失去判别力，必须响亮地红。
	canonicalEst := estimateProjectionTokens(canonical)
	if canonicalEst < dietLine(window) {
		t.Fatalf("fixture decayed: canonical estimate %d < pre-fix line %d (misjudgment shape no longer reproduced)", canonicalEst, dietLine(window))
	}

	path := writeHealthTranscript(t, canonical)
	covered := len(canonical) - 10 // 全部折叠，仅留尾 10 条在投影外
	sidecarBefore := saveTL2107Sidecar(t, path, canonical, covered, "")
	viewEst, viewMsgs := tl2107ViewEstimate(t, path, canonical)
	if viewEst >= dietLine(window) {
		t.Fatalf("fixture view must fit: view estimate %d >= line %d", viewEst, dietLine(window))
	}
	if ratio := canonicalEst / viewEst; ratio < 50 {
		t.Fatalf("fixture shape decayed: inflated/actual ratio %d× < 50× (field shape 139×)", ratio)
	}

	report := InspectSessionHealth(path, HealthInspectOptions{WindowTokens: window})
	t.Logf("tl2107 readings: canonical_estimate=%d served_view_estimate=%d ratio=%.1fx window=%d view_msgs=%d",
		canonicalEst, report.EstimatedProjectionTokens, float64(canonicalEst)/float64(report.EstimatedProjectionTokens), window, viewMsgs)
	if !report.Healthy {
		t.Fatalf("folded session (served view ≈%d/%d) flagged unhealthy: tokens=%d issues=%+v",
			viewEst, window, report.ProjectionTokens, report.Issues)
	}
	for _, iss := range report.Issues {
		if iss.Code == HealthProjectionOverflow {
			t.Fatalf("projection_over misreport survived the fix: %+v", iss)
		}
	}
	if report.TokenSource != HealthTokenSourceProjectionEstimate {
		t.Fatalf("token source = %q, want the estimate leg %q", report.TokenSource, HealthTokenSourceProjectionEstimate)
	}
	if report.EstimatedProjectionTokens != viewEst {
		t.Fatalf("estimate %d not aligned to the served view (%d): covered originals are being re-priced",
			report.EstimatedProjectionTokens, viewEst)
	}

	// 消费侧只读：健康判据不得改写投影 sidecar（零 sidecar 同步代价）。
	sidecarAfter, err := os.ReadFile(ContextStatePath(path))
	if err != nil {
		t.Fatalf("re-read sidecar: %v", err)
	}
	if !bytes.Equal(sidecarBefore, sidecarAfter) {
		t.Fatal("health inspection rewrote the projection sidecar (must stay read-only)")
	}
}

// 对偶①：sidecar 哈希失效（covered 前缀被篡改）→ fail-closed 回退 canonical
// 全量计价 = 修前行为，真超窗形态仍报 projection_over（护栏不削弱）。
func TestTl2107InvalidSidecarFallsBackToCanonicalOverflow(t *testing.T) {
	const window = 100_000
	canonical := buildTL2107FoldedSession()
	if estimateProjectionTokens(canonical) < dietLine(window) {
		t.Fatal("fixture decayed: canonical must breach the pre-fix line")
	}
	path := writeHealthTranscript(t, canonical)
	saveTL2107Sidecar(t, path, canonical, len(canonical)-10, "deadbeef-tampered-prefix")

	report := InspectSessionHealth(path, HealthInspectOptions{WindowTokens: window})
	if report.Healthy {
		t.Fatalf("tampered sidecar must not align the estimate: tokens=%d", report.ProjectionTokens)
	}
	assertTL2107Overflow(t, report, "estimate_view="+estimateViewCanonical)
}

// 对偶②：sidecar 缺失（无折叠事实）→ canonical 全量计价，真超窗仍报
// （tl1955/tl2015 形态的既有守护面原样保留）。
func TestTl2107MissingSidecarKeepsCanonicalOverflowVerdict(t *testing.T) {
	const window = 100_000
	canonical := buildTL2107FoldedSession()
	path := writeHealthTranscript(t, canonical)

	report := InspectSessionHealth(path, HealthInspectOptions{WindowTokens: window})
	if report.Healthy {
		t.Fatalf("canonical-only over-window session must stay flagged: tokens=%d", report.ProjectionTokens)
	}
	assertTL2107Overflow(t, report, "estimate_view="+estimateViewCanonical)
}

// 对偶③：投影视图本身真超窗（短摘要 + 超长未覆盖尾）→ 视图口径下仍报
// overflow，Detail 带 estimate_view=projection + covered_count 留痕——
// 对齐不遮蔽真超窗。
func TestTl2107GenuinelyOverWindowViewStillReported(t *testing.T) {
	const window = 100_000
	canonical := buildTL2107FoldedSession()
	path := writeHealthTranscript(t, canonical)
	covered := 100 // 只折叠头 100 条，尾 1301 条 ≈300K 估算 tokens 留在线上
	saveTL2107Sidecar(t, path, canonical, covered, "")

	viewEst, _ := tl2107ViewEstimate(t, path, canonical)
	if viewEst < dietLine(window) {
		t.Fatalf("fixture decayed: served view must breach the line, got %d", viewEst)
	}

	report := InspectSessionHealth(path, HealthInspectOptions{WindowTokens: window})
	if report.Healthy {
		t.Fatalf("genuinely over-window served view must stay flagged: tokens=%d", report.ProjectionTokens)
	}
	assertTL2107Overflow(t, report, "estimate_view="+estimateViewProjection)
	for _, iss := range report.Issues {
		if iss.Code == HealthProjectionOverflow && !strings.Contains(iss.Detail, "covered_count="+strconv.Itoa(covered)) {
			t.Fatalf("overflow detail must carry the projected-view coverage: %+v", iss)
		}
	}
}

// assertTL2107Overflow pins the overflow issue and its Detail provenance key.
func assertTL2107Overflow(t *testing.T, report SessionHealthReport, detailNeedle string) {
	t.Helper()
	found := false
	for _, iss := range report.Issues {
		if iss.Code != HealthProjectionOverflow {
			continue
		}
		if iss.SuggestedAction != "diet" {
			t.Fatalf("overflow issue lost its diet suggestion: %+v", iss)
		}
		if !strings.Contains(iss.Detail, detailNeedle) {
			t.Fatalf("overflow detail %q missing %q", iss.Detail, detailNeedle)
		}
		found = true
	}
	if !found {
		t.Fatalf("missing projection_overflow issue: %+v", report.Issues)
	}
}

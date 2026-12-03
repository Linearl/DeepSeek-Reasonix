package agent

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl1955：重启 Diet 自检两处通用估算虚高修复验收矩阵。
//
// 事故现场（2026-12-02 fork开发-新16）：无持久化 ContextBaseline 时，
// SelfHealOpenSession 退回 estimateProjectionTokens(msgs)：
//  1. Diet strip_images 写下的已剥离图片占位串落入 imageEstimateTokens 的
//     2048 tokens/张兜底分支（6 条占位 = +12,288 空气费）；
//  2. estimateProjectionTokens 文本侧错走 estimateMessagesTokens（1 rune = 1 token），
//     将 ~355K 真实 tokens 英文/代码混合会话虚高到 939K+，叠加占位费撞穿 950K 红线。
//
// 本测试覆盖全部 4 项验收维度：
//  1. 复现现场：~355K 真实 tokens 英文/代码混合 + 6 条已剥离占位图 → 估算落 ~355K，不误触发 Diet；
//  2. 占位图精确 + 真图对偶：6 条已剥离占位串图片增量为 0，真图（合法头/损坏头/HTTP/file-api）维持原计价与 2048 兜底；
//  3. 破坏即红对偶：真实 >= 95% 窗口的超窗会话（无 baseline）仍正常触发 Diet 保护；
//  4. 中文/CJK 合理性：纯中文及中英混合估算在合理区间，纯中文真超窗不漏保护。

// legacyTL1955ProjectionEstimate reproduces the pre-tl1955 buggy projection
// estimator (1 rune = 1 token text census + 2048/image fallback on stripped
// placeholders) solely to prove our incident fixture would have tripped the
// 950K red line before the fix (anti-fake-green guard).
func legacyTL1955ProjectionEstimate(msgs []provider.Message) int {
	tokens := estimateMessagesTokens(msgs)
	for _, m := range msgs {
		if m.LocalOnly {
			continue
		}
		for _, img := range m.Images {
			_, payload, ok := provider.ParseImageDataURL(img)
			if !ok {
				tokens += imageEstimateFallbackTokens
				continue
			}
			if _, _, ok := sniffEncodedImageDimensions(payload); !ok {
				tokens += imageEstimateFallbackTokens
				continue
			}
			tokens += imageEstimateTokens(img)
		}
	}
	return tokens
}

// buildTL1955IncidentTranscript builds an English/code-heavy session (~355K
// real tokens ≈ 1.42M UTF-8 bytes) plus 6 Diet-stripped image placeholders.
// Under the pre-tl1955 buggy estimator (1 rune = 1 token + 6×2048), it crossed
// the 950K Diet line on a 1M window; under the fixed estimator it sits ~355K.
func buildTL1955IncidentTranscript() []provider.Message {
	// Mix of Go code and English analysis (~1000 ASCII bytes per turn chunk).
	codeBlock := strings.Repeat("func handleRequest(ctx context.Context, req *Request) error { return dispatch(ctx, req) }\n", 10)
	proseBlock := strings.Repeat("Investigated the context projection estimate and confirmed token calibration stays accurate. ", 10)

	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "You are Reasonix, a coding agent."},
	}
	// 6 turns carrying Diet-stripped image placeholders (exact stripMessageImages output).
	for i := 0; i < 6; i++ {
		rawDataURL := fmt.Sprintf("data:image/png;base64,fake-screenshot-payload-%d", i)
		msgs = append(msgs, provider.Message{
			Role:    provider.RoleUser,
			Content: fmt.Sprintf("review screenshot %d: %s", i, proseBlock),
			Images:  []string{strippedImagePlaceholderFor(rawDataURL)},
		})
	}
	// ~1.40M bytes of English + Go code → real ~355K tokens, legacy ~1.40M+ tokens.
	// Use 700 assistant+user turns of ~2000 bytes each = ~1.40M bytes.
	for i := 0; i < 700; i++ {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleUser, Content: proseBlock},
			provider.Message{Role: provider.RoleAssistant, Content: codeBlock},
		)
	}
	return msgs
}

// 验收 1：复现 2026-12-02 事故现场（~355K 真实 tokens 英文/代码混合 + 6 条已剥离
// 占位图，无 ContextBaseline）→ 估算值落在 ~355K 合理区间，InspectSessionHealth
// 判 healthy 且 DietSessionMessages 不触发。
func TestTL1955IncidentSessionDoesNotFalseTriggerDiet(t *testing.T) {
	const window = 1_000_000
	msgs := buildTL1955IncidentTranscript()

	// Anti-fake-green: pre-fix estimator MUST cross the 950K line on this fixture.
	legacy := legacyTL1955ProjectionEstimate(msgs)
	if legacy < dietLine(window) {
		t.Fatalf("fixture decayed: pre-fix estimate %d < 95%% diet line %d", legacy, dietLine(window))
	}

	est := estimateProjectionTokens(msgs)
	t.Logf("incident fixture: pre-fix=%d fixed=%d window=%d diet_line=%d", legacy, est, window, dietLine(window))
	if est < 300_000 || est > 420_000 {
		t.Fatalf("estimateProjectionTokens = %d, want in [300000, 420000] (~355K real tokens)", est)
	}

	path := writeHealthTranscript(t, msgs)
	report := InspectSessionHealth(path, HealthInspectOptions{WindowTokens: window})
	if !report.Healthy {
		t.Fatalf("355K session with 6 stripped placeholders flagged unhealthy: tokens=%d issues=%+v",
			report.ProjectionTokens, report.Issues)
	}
	if report.TokenSource != HealthTokenSourceProjectionEstimate {
		t.Fatalf("token source = %q, want %q", report.TokenSource, HealthTokenSourceProjectionEstimate)
	}
	if report.EstimatedProjectionTokens != est {
		t.Fatalf("report.EstimatedProjectionTokens = %d, want %d", report.EstimatedProjectionTokens, est)
	}

	_, actions, changed := DietSessionMessages(msgs, window)
	if changed || len(actions) > 0 {
		t.Fatalf("DietSessionMessages must not fire on ~355K session: changed=%v actions=%+v", changed, actions)
	}
}

// 验收 2：6 条已剥离图片占位串的图片 token 增量严格为 0；同时对偶验证真实图片
// （合法头按分辨率、小图按 floor、损坏/未知头真图片 payload + HTTP URL + file-api
// 维持 2048 兜底计价）完全不受削弱。
func TestTL1955StrippedImagePlaceholdersZeroAndRealImagesKept(t *testing.T) {
	placeholders := []string{
		strippedImagePlaceholderFor("data:image/png;base64,shot0"),
		strippedImagePlaceholderFor("data:image/png;base64,shot1"),
		strippedImagePlaceholderFor("data:image/jpeg;base64,shot2"),
		strippedImagePlaceholderFor("data:image/webp;base64,shot3"),
		"[image: stripped]",
		"<2 images data URL(s) stripped, tl1748>",
	}
	for _, p := range placeholders {
		if got := imageEstimateTokens(p); got != 0 {
			t.Fatalf("imageEstimateTokens(%q) = %d, want 0", p, got)
		}
	}

	// 同形对照：6 条带已剥离占位图的消息 vs 剥掉 Images 后的纯文本消息 → 增量严格为 0。
	withStripped := make([]provider.Message, 0, len(placeholders)+1)
	withStripped = append(withStripped, provider.Message{Role: provider.RoleSystem, Content: "sys"})
	for i, p := range placeholders {
		withStripped = append(withStripped, provider.Message{
			Role:    provider.RoleUser,
			Content: fmt.Sprintf("turn %d analysis text", i),
			Images:  []string{p},
		})
	}
	control := make([]provider.Message, len(withStripped))
	copy(control, withStripped)
	for i := range control {
		control[i].Images = nil
	}

	gotWith := estimateProjectionTokens(withStripped)
	gotControl := estimateProjectionTokens(control)
	t.Logf("6 stripped placeholders: with=%d control=%d delta=%d", gotWith, gotControl, gotWith-gotControl)
	if delta := gotWith - gotControl; delta != 0 {
		t.Fatalf("6 stripped placeholders added %d tokens (with=%d control=%d), want 0", delta, gotWith, gotControl)
	}
	// 全仓同机制验证：imageEstimateTokensOf 与 computeContextComposition 同步为 0。
	if imgTok := imageEstimateTokensOf(provider.Request{Messages: withStripped}); imgTok != 0 {
		t.Fatalf("imageEstimateTokensOf(stripped) = %d, want 0", imgTok)
	}
	comp := computeContextComposition(withStripped, nil, func(s string) int { return len(s) / 4 })
	if comp.ImageTokens != 0 {
		t.Fatalf("ContextComposition.ImageTokens(stripped) = %d, want 0", comp.ImageTokens)
	}
	// 若占位串写在纯文本 Content 中，按实际文本长度估算（绝不是 2048/条）。
	contentPlaceholderMsgs := []provider.Message{
		{Role: provider.RoleUser, Content: strings.Join(placeholders, "\n")},
	}
	contentEst := estimateProjectionTokens(contentPlaceholderMsgs)
	if contentEst <= 0 || contentEst >= 500 {
		t.Fatalf("text-content placeholder estimate = %d, want small text-length token count (<500)", contentEst)
	}

	// 对偶验证：真实图片维持原分辨率 / 2048 兜底计价保护不变。
	hd := pngDataURL(1920, 1080)
	if got := imageEstimateTokens(hd); got < 1600 || got > 2400 {
		t.Fatalf("real 1080p PNG estimate = %d, want [1600, 2400]", got)
	}
	icon := pngDataURL(32, 32)
	if got := imageEstimateTokens(icon); got != imageEstimateTokenFloor {
		t.Fatalf("real 32x32 icon estimate = %d, want floor %d", got, imageEstimateTokenFloor)
	}
	corruptPayload := "data:image/png;base64," + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("X"), 4096))
	if got := imageEstimateTokens(corruptPayload); got != imageEstimateFallbackTokens {
		t.Fatalf("corrupt-header real data URL = %d, want fallback %d", got, imageEstimateFallbackTokens)
	}
	unknownHeader := "data:image/heic;base64," + base64.StdEncoding.EncodeToString([]byte("ftypheic-unknown-header-bytes"))
	if got := imageEstimateTokens(unknownHeader); got != imageEstimateFallbackTokens {
		t.Fatalf("unknown-header real data URL = %d, want fallback %d", got, imageEstimateFallbackTokens)
	}
	if got := imageEstimateTokens("https://example.com/screen.png"); got != imageEstimateFallbackTokens {
		t.Fatalf("HTTP image URL = %d, want fallback %d", got, imageEstimateFallbackTokens)
	}
	if got := imageEstimateTokens("file-api-998877"); got != imageEstimateFallbackTokens {
		t.Fatalf("Files API image id = %d, want fallback %d", got, imageEstimateFallbackTokens)
	}
}

// 验收 3（破坏即红对偶）：无 baseline 时，真实估算 >= 95% 窗口的超窗会话仍必须
// 触发 projection_overflow 与 Diet 折叠保护，证明防爆窗安全网未被削弱。
func TestTL1955RealOverWindowSessionStillTriggersDiet(t *testing.T) {
	const window = 100_000
	// 100K 窗口的 95% 红线 = 95,000 tokens ≈ 380,000 ASCII bytes。
	// 构造 40 条 × 10,000 ASCII bytes = 400,000 bytes ≈ 100,000 tokens (>= 95,000)。
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "You are Reasonix."},
	}
	chunk := strings.Repeat("0123456789", 1000) // 10,000 bytes → 2,500 tokens
	for i := 0; i < 40; i++ {
		role := provider.RoleUser
		if i%2 == 1 {
			role = provider.RoleAssistant
		}
		msgs = append(msgs, provider.Message{Role: role, Content: chunk})
	}
	// 附带一条已剥离占位图：验证 Diet 不会把它错报为 strip_images=done。
	msgs[1].Images = []string{strippedImagePlaceholderFor("data:image/png;base64,old")}

	est := estimateProjectionTokens(msgs)
	if est < dietLine(window) {
		t.Fatalf("over-window fixture estimate %d < diet line %d", est, dietLine(window))
	}

	path := writeHealthTranscript(t, msgs)
	report := InspectSessionHealth(path, HealthInspectOptions{WindowTokens: window})
	if report.Healthy {
		t.Fatalf("real over-window session (%d/%d) was not flagged unhealthy", est, window)
	}
	hasOverflow := false
	for _, iss := range report.Issues {
		if iss.Code == HealthProjectionOverflow && iss.SuggestedAction == "diet" {
			hasOverflow = true
		}
	}
	if !hasOverflow {
		t.Fatalf("missing projection_overflow/diet issue: %+v", report.Issues)
	}

	folded, actions, changed := DietSessionMessages(msgs, window)
	if !changed {
		t.Fatalf("DietSessionMessages failed to protect over-window session: actions=%+v", actions)
	}
	actionStatus := map[string]string{}
	for _, a := range actions {
		actionStatus[a.Action] = a.Status
	}
	if actionStatus[HealActionFold] != "done" {
		t.Fatalf("fold action status = %q, want done: %+v", actionStatus[HealActionFold], actions)
	}
	if actionStatus[HealActionStripImages] != "skipped" {
		t.Fatalf("already-stripped placeholder must not report strip_images=done, got %q: %+v",
			actionStatus[HealActionStripImages], actions)
	}
	if after := estimateProjectionTokens(folded); after >= dietLine(window) {
		t.Fatalf("post-diet estimate %d still >= diet line %d", after, dietLine(window))
	}

	// 95% 阈值底线对照：约 90%（360,000 bytes ≈ 90,000 tokens < 95,000）不触发。
	underMsgs := msgs[:37] // 1 system + 36 × 10,000 bytes ≈ 90,000 tokens
	if underReport := InspectSessionHealth(writeHealthTranscript(t, underMsgs), HealthInspectOptions{WindowTokens: window}); !underReport.Healthy {
		t.Fatalf("90%% session (%d/%d) must stay healthy: %+v", underReport.ProjectionTokens, window, underReport.Issues)
	}
}

// 验收 4：纯中文及中英混合长会话估算合理性（汉字 3B × 0.25 = 0.75 tok/字，
// 既不虚高误杀，也不 4× 低估导致纯中文超窗漏保护）。
func TestTL1955CJKAndMixedProjectionEstimateReasonable(t *testing.T) {
	const window = 1_000_000

	// 4a. 纯中文中等长会话：440,000 汉字（1.32M UTF-8 bytes）→ ~330K tokens（0.75 tok/字），
	// 既不会被按 rune/4 低估成 110K，也不会误触发 1M 窗口 Diet。
	cjkUnit := strings.Repeat("上下文压缩投影估算校准", 1000) // 11,000 runes = 33,000 bytes
	cjkFit := []provider.Message{{Role: provider.RoleSystem, Content: "系统提示"}}
	for i := 0; i < 40; i++ {
		cjkFit = append(cjkFit, provider.Message{Role: provider.RoleUser, Content: cjkUnit})
	}
	fitEst := estimateProjectionTokens(cjkFit)
	// 440,000 汉字 × 0.75 = 330,000 tokens。
	if fitEst < 300_000 || fitEst > 360_000 {
		t.Fatalf("440K-hanzi estimate = %d, want in [300000, 360000] (no 4x under-estimate)", fitEst)
	}
	if rep := InspectSessionHealth(writeHealthTranscript(t, cjkFit), HealthInspectOptions{WindowTokens: window}); !rep.Healthy {
		t.Fatalf("440K-hanzi session (%d/1M) should stay healthy: %+v", fitEst, rep.Issues)
	}

	// 4b. 纯中文真超窗会话：1,430,000 汉字（4.29M UTF-8 bytes）→ ~1.07M tokens >= 950K，
	// 必须触发 Diet 保护（验证不会因 4× 低估而漏保护）。
	cjkOverflow := []provider.Message{{Role: provider.RoleSystem, Content: "系统提示"}}
	for i := 0; i < 130; i++ {
		cjkOverflow = append(cjkOverflow, provider.Message{Role: provider.RoleAssistant, Content: cjkUnit})
	}
	overEst := estimateProjectionTokens(cjkOverflow)
	if overEst < dietLine(window) {
		t.Fatalf("1.43M-hanzi overflow estimate = %d, want >= %d (must not under-estimate CJK)", overEst, dietLine(window))
	}
	if rep := InspectSessionHealth(writeHealthTranscript(t, cjkOverflow), HealthInspectOptions{WindowTokens: window}); rep.Healthy {
		t.Fatalf("1.43M-hanzi overflow session (%d/1M) must trigger overflow protection", overEst)
	}

	// 4c. 中英混合长会话：220K 汉字（660KB → 165K tok）+ ~792KB 英文（~198K tok）≈ 363K tokens。
	enUnit := strings.Repeat("context window calibration check ", 300) // ~9,900 bytes
	mixed := []provider.Message{{Role: provider.RoleSystem, Content: "sys"}}
	for i := 0; i < 20; i++ {
		mixed = append(mixed, provider.Message{Role: provider.RoleUser, Content: cjkUnit})
	}
	for i := 0; i < 80; i++ {
		mixed = append(mixed, provider.Message{Role: provider.RoleAssistant, Content: enUnit})
	}
	mixedEst := estimateProjectionTokens(mixed)
	t.Logf("CJK estimates: 440K_hanzi=%d 1.43M_hanzi=%d mixed_220K_hanzi_792KB_en=%d", fitEst, overEst, mixedEst)
	if mixedEst < 310_000 || mixedEst > 400_000 {
		t.Fatalf("mixed CJK+EN estimate = %d, want in [310000, 400000]", mixedEst)
	}
	if rep := InspectSessionHealth(writeHealthTranscript(t, mixed), HealthInspectOptions{WindowTokens: window}); !rep.Healthy {
		t.Fatalf("mixed 350K session (%d/1M) should stay healthy: %+v", mixedEst, rep.Issues)
	}
}

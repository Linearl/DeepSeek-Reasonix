package agent

// tl2672 per-message wire shape 统计：把读路径 miss 真算的全 transcript 扫描
// 挪到写入时刻（155k token 实测 102ms/读 → 14ms）。统计线对齐
// normalizeModelRequestMessages → requestCalibrationTextShape 常态形态。

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"reasonix/internal/provider"
)

// msgShapeParts 分解一条消息在三条统计线上的 per-message 贡献。
type msgShapeParts struct {
	// base 组：无条件下计入的字段——每条 4 前缀 + role + Content（剥离后）+
	// Name + ToolCallID + tool calls（每 call 8 前缀 + ID + Name + Arguments）。
	baseChars    int64
	baseCJKRunes int64
	baseCJKBytes int64
	// reasoning 组：ReasoningContent。读侧计入条件：assistant &&
	// (hasToolCalls || policy.ReplaysOrdinaryReasoning)。
	reasoningChars    int64
	reasoningCJKRunes int64
	reasoningCJKBytes int64
	// items 组：ResponsesItems。读侧计入条件：policy.ReplaysResponsesItems。
	itemsChars    int64
	itemsCJKRunes int64
	itemsCJKBytes int64
	// search 组：ServerSearch estimate 面（ID/Query/hit Title/URL），恒计入。
	searchChars    int64
	searchCJKRunes int64
	searchCJKBytes int64
	// compactChars：msgChars 线——原始（未剥离）Content + call Name/Arguments
	// 字节（observedContextTokens 的 charsOfMessages 口径）。
	compactChars int64
	// imageTokens：images/video 的分辨率折算价（imageEstimateTokensOf 口径）。
	imageTokens int

	assistant    bool
	hasToolCalls bool
	// suspectArgs：存在非空且非法 JSON 的 ToolCall.Arguments——wire 可能被
	// RepairRejectedArguments 的 never-ran 分支改写为 "{}"（跨消息判定），
	// 带此旗标的表读侧不用（fail-open）。
	suspectArgs bool
	// zero 是 projectMessages 剔除（LocalOnly）后的空 cell——两条线贡献全零，
	// 但仍占表项以保持逐条对位。
	zero bool
}

func (p *msgShapeParts) addString(group *shapeGroup, s string) {
	group.chars += int64(len(s))
	for _, r := range s {
		if isCJKRune(r) {
			group.cjkRunes++
			group.cjkBytes += int64(utf8.RuneLen(r))
		}
	}
}

// shapeGroup 是一组 (chars, cjkRunes, cjkBytes) 累计。
type shapeGroup struct {
	chars    int64
	cjkRunes int64
	cjkBytes int64
}

func (g *shapeGroup) add(o shapeGroup) {
	g.chars += o.chars
	g.cjkRunes += o.cjkRunes
	g.cjkBytes += o.cjkBytes
}

// msgShapePartsOf 统计一条消息的 wire 形态贡献：漏斗（写入时）与读侧现算
// 共用的唯一统计体。只读——不修改入参消息（ToolCalls 与 canonical 共享底层数
// 数组），空参数的 "{}" 修复只体现在统计字节上。
func msgShapePartsOf(m provider.Message) msgShapeParts {
	// ModelMessages per-msg：健康消息原样（无拷贝），需要投影时字段剥离/
	// LocalOnly 剔除——被剔除的消息全零。
	visible := provider.ModelMessages([]provider.Message{m})
	if len(visible) == 0 {
		return msgShapeParts{zero: true}
	}
	w := visible[0]
	if w.LocalOnly {
		return msgShapeParts{zero: true}
	}
	// user 尾剥离：与 normalizeModelRequestMessages 同一正则同一条件。
	if w.Role == provider.RoleUser {
		w.Content = reTrailingExecutionPolicy.ReplaceAllString(w.Content, "")
	}
	p := msgShapeParts{
		assistant:    w.Role == provider.RoleAssistant,
		hasToolCalls: len(w.ToolCalls) > 0,
	}
	var base, reasoning, items, search shapeGroup
	base.chars += 4 // 每条消息 4 字符前缀（requestCalibrationTextShape）
	p.addString(&base, string(w.Role))
	p.addString(&base, w.Content)
	// reasoning 组无条件下（assistant 线）——计入与否的 policy/hasToolCalls
	// 条件在 calibrationCounts 切换（dangling reasoning 的无 calls 形态也要
	// 能在 ReplaysOrdinaryReasoning 下计入）。
	if p.assistant {
		p.addString(&reasoning, w.ReasoningContent)
	}
	p.addString(&base, w.Name)
	p.addString(&base, w.ToolCallID)
	base.chars += 8 * int64(len(w.ToolCalls))
	for _, call := range w.ToolCalls {
		p.addString(&base, call.ID)
		p.addString(&base, call.Name)
		// RepairRejectedArguments 单条模拟：空参数恒修复 "{}"（无跨消息
		// 依赖）；非空非法 JSON 参数上抛 suspectArgs——never-ran 分支依赖
		// 后继 tool run（跨消息），读侧对该表 fail-open 全量。
		args := call.Arguments
		if strings.TrimSpace(args) == "" {
			args = "{}"
		} else {
			var parsed map[string]json.RawMessage
			if json.Unmarshal([]byte(args), &parsed) != nil || parsed == nil {
				p.suspectArgs = true
			}
		}
		p.addString(&base, args)
	}
	for _, item := range w.ResponsesItems {
		p.addString(&items, string(item))
	}
	for _, s := range w.ServerSearch {
		provider.WalkServerSearchEstimate(s, func(str string) { p.addString(&search, str) })
	}
	p.baseChars, p.baseCJKRunes, p.baseCJKBytes = base.chars, base.cjkRunes, base.cjkBytes
	p.reasoningChars, p.reasoningCJKRunes, p.reasoningCJKBytes = reasoning.chars, reasoning.cjkRunes, reasoning.cjkBytes
	p.itemsChars, p.itemsCJKRunes, p.itemsCJKBytes = items.chars, items.cjkRunes, items.cjkBytes
	p.searchChars, p.searchCJKRunes, p.searchCJKBytes = search.chars, search.cjkRunes, search.cjkBytes
	// compact 线：msgChars 口径——原始（未剥离）Content + call Name/Arguments。
	if m.LocalOnly {
		return p // calibration 线在 LocalOnly 上本就跳过；compact 线记 0
	}
	p.compactChars += int64(len(m.Content))
	for _, tc := range m.ToolCalls {
		p.compactChars += int64(len(tc.Name) + len(tc.Arguments))
	}
	p.imageTokens = msgImageEstimateTokens(w)
	return p
}

// msgImageEstimateTokens 是 imageEstimateTokensOf 的单条形态。
func msgImageEstimateTokens(m provider.Message) int {
	n := 0
	for _, img := range m.Images {
		n += imageEstimateTokens(img)
	}
	for _, v := range m.Video {
		n += videoEstimateTokens(v)
	}
	return n
}

// calibrationCounts 按 policy 组合出 requestCalibrationTextShape 的
// (chars, cjkRunes, cjkBytes) 三元组的消息段贡献。
func (p msgShapeParts) calibrationCounts(policy provider.SharedWindowInputPolicy) (chars, cjkRunes, cjkBytes int64) {
	chars, cjkRunes, cjkBytes = p.baseChars, p.baseCJKRunes, p.baseCJKBytes
	if p.assistant && (p.hasToolCalls || policy.ReplaysOrdinaryReasoning) {
		chars += p.reasoningChars
		cjkRunes += p.reasoningCJKRunes
		cjkBytes += p.reasoningCJKBytes
	}
	if policy.ReplaysResponsesItems {
		chars += p.itemsChars
		cjkRunes += p.itemsCJKRunes
		cjkBytes += p.itemsCJKBytes
	}
	// ServerSearch 恒计入（requestCalibrationTextShape 无条件遍历）。
	chars += p.searchChars
	cjkRunes += p.searchCJKRunes
	cjkBytes += p.searchCJKBytes
	return chars, cjkRunes, cjkBytes
}

func (p *msgShapeParts) add(o msgShapeParts) {
	p.baseChars += o.baseChars
	p.baseCJKRunes += o.baseCJKRunes
	p.baseCJKBytes += o.baseCJKBytes
	p.reasoningChars += o.reasoningChars
	p.reasoningCJKRunes += o.reasoningCJKRunes
	p.reasoningCJKBytes += o.reasoningCJKBytes
	p.itemsChars += o.itemsChars
	p.itemsCJKRunes += o.itemsCJKRunes
	p.itemsCJKBytes += o.itemsCJKBytes
	p.searchChars += o.searchChars
	p.searchCJKRunes += o.searchCJKRunes
	p.searchCJKBytes += o.searchCJKBytes
	p.compactChars += o.compactChars
	p.imageTokens += o.imageTokens
	p.assistant = p.assistant || o.assistant
	p.hasToolCalls = p.hasToolCalls || o.hasToolCalls
	p.suspectArgs = p.suspectArgs || o.suspectArgs
}

package agent

import (
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
)

// tl2136：决策模式 system prompt 注入块（方案 B 三点拍板的落地构建器）。
//
// 注入面从 desktop 消息尾（任务 801 Phase 3 的 arm/pending/CAS/rearm 状态机）
// 整体迁到 system prompt 尾部追加点：
//  1. 只进 system prompt——局部压缩只折叠消息区，system 前缀天然免疫，
//     「局部压缩吞注入块」（问题 A）在结构上根治；
//  2. 无状态机——恒注入：boot 组装与压缩后 memoryReload 重组两个安全点
//     都追加，全部会话模式一致，不区分 autopilot；
//  3. 旧会话：一次全量压缩后 memoryReload 从权威源（固化文件）现读现拼，
//     块自然长出，无需重启。
//
// 幂等性照抄 tl1859 先例（applySessionCollabIndexBlock：strip 旧段再追加，
// 复用代际不累积）：调用方（internal/boot applyPromptTailBlocks）先剥 collab
// 尾段，再经本文件 ApplyDecisionPatternsBlock 剥旧 decision 块、追加新块，
// 最后由 collab 的 strip+append 收尾——两个尾块各恰一份。与 collab 段的差异：
// 决策模式文件内容可在两次重组之间漂移（用户编辑固化文件），所以剥离不能
// 用精确内容后缀匹配（tl1859 形态），改用标签界定的区域正则，内容无关。
//
// 开关语义维持任务 801 原状：experimental_decision_patterns 关 = 整链短路
// （off = zero behaviour）；分档开关 experimental_decision_patterns_layered
// 开且文件可解析出索引行时注入索引形态，否则回退全文形态（tl1772 分层，
// 永不注入空块）。两开关由 boot 快照传入（boot 档位族 restart-to-apply
// 语义），文件内容每次重组现读。
//
// 禁区条款沿用：文件不存在/为空静默跳过（零降级噪音）；不可读只 warning
// 不阻断组装。

// decisionPatternIDRe extracts the DP id from a固化条目标题（如
// "## DP-0001（2026-11-17 固化）" → "DP-0001"）。编号是索引行与全文之间的
// 唯一寻址锚，没有编号的标题无法被按需读取引用，直接跳过。
var decisionPatternIDRe = regexp.MustCompile(`DP-\d+`)

// decisionPatternsIndexLines flattens the solidified file into the tl1772
// index: one line per DP entry, "DP-NNNN 场景关键词→决策一句话". Only the
// task-801 four-part shape (## DP-… heading + "- 场景：" / "- 决策：" bullets)
// yields lines; anything else (header blockquote, the trailing meta comment,
// entries missing both bullets) is skipped. Returns nil when nothing parses —
// the caller then falls back to the full-content injection.
func decisionPatternsIndexLines(content string) []string {
	var lines []string
	id := ""
	scene := ""
	decision := ""
	flush := func() {
		if id != "" && (scene != "" || decision != "") {
			lines = append(lines, fmt.Sprintf("%s %s→%s",
				id,
				decisionPatternsIndexSnippet(scene, decisionPatternsIndexSceneRunes),
				decisionPatternsIndexSnippet(decision, decisionPatternsIndexDecisionRunes)))
		}
		id, scene, decision = "", "", ""
	}
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			flush()
			if m := decisionPatternIDRe.FindString(trimmed); m != "" {
				id = m
			}
			continue
		}
		if id == "" {
			continue
		}
		switch {
		case scene == "" && strings.HasPrefix(trimmed, "- 场景"):
			scene = decisionPatternsBulletText(trimmed, "- 场景")
		case decision == "" && strings.HasPrefix(trimmed, "- 决策"):
			decision = decisionPatternsBulletText(trimmed, "- 决策")
		}
	}
	flush()
	return lines
}

// decisionPatternsIndexSceneRunes / decisionPatternsIndexDecisionRunes cap the
// two index fields so an 18-entry file stays ≈1.5KB (≈90B/line): the index is
// a keyword hint pointing at the full text, not a replacement for it.
const (
	decisionPatternsIndexSceneRunes    = 10
	decisionPatternsIndexDecisionRunes = 16
)

// decisionPatternsBulletText strips the "- 场景" / "- 决策" bullet prefix and
// the following colon (full- or half-width) from a solidified-file line.
func decisionPatternsBulletText(trimmed, prefix string) string {
	rest := strings.TrimPrefix(trimmed, prefix)
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "：") {
		rest = strings.TrimPrefix(rest, "：")
	} else if strings.HasPrefix(rest, ":") {
		rest = strings.TrimPrefix(rest, ":")
	}
	return strings.TrimSpace(rest)
}

// decisionPatternsIndexSnippet trims and rune-safely caps a field, appending
// an ellipsis when truncated (CJK-safe: []rune slicing, never byte slicing).
func decisionPatternsIndexSnippet(s string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return string(runes[:maxRunes]) + "…"
}

// readDecisionPatternsContentFrom reads and trims the file: a missing or empty
// file resolves to "" silently; an unreadable file warns and degrades to no
// injection — never blocks assembly.
func readDecisionPatternsContentFrom(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("agent: decision-patterns file unreadable; skipping injection (task 801/tl2136)", "path", path, "err", err)
		}
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// DecisionPatternsSystemOptions carries the boot-snapshot gates for the
// system-prompt decision-patterns block. Zero value (Enabled=false) renders
// nothing and strips nothing new — behaviour identical to pre-tl2136.
type DecisionPatternsSystemOptions struct {
	// Enabled mirrors cfg.Agent.ExperimentalDecisionPatterns (task 801 master
	// lab switch). Off = the whole chain short-circuits.
	Enabled bool
	// Layered mirrors cfg.Agent.ExperimentalDecisionPatternsLayered (tl1772):
	// inject the per-entry index instead of the full text when the file parses.
	Layered bool
	// Path is the resolved solidified-file path (config override or the
	// DefaultDecisionPatternFilePath default), resolved by boot. Empty path =
	// solidification unavailable = no block.
	Path string
}

// decisionPatternsSystemBlockRe matches one whole system-side decision-patterns
// block including its "\n\n" seam, so re-composition can strip stale copies
// whose content drifted from the current file (exact-suffix stripping — the
// tl1859 collab form — cannot see content drift). The block is only ever
// written by this file's appends at the two boot assembly points; the model
// never writes into the system prompt, so every match is our own residue.
var decisionPatternsSystemBlockRe = regexp.MustCompile(`(?s)\n\n<decision-patterns>.*?</decision-patterns>`)

// DecisionPatternsSystemBlock reads the solidified file fresh (每次重组现读
// 权威源) and renders the system-prompt block. Returns "" when the switch is
// off, the path is unset, or the file is missing/empty — silent degradation.
func DecisionPatternsSystemBlock(opts DecisionPatternsSystemOptions) string {
	if !opts.Enabled || strings.TrimSpace(opts.Path) == "" {
		return ""
	}
	content := readDecisionPatternsContentFrom(opts.Path)
	if content == "" {
		return ""
	}
	// tl1772 分层形态：开关开且文件能解析出至少一条索引行才走索引注入；解析
	// 不出（格式漂移/全部条目缺场景与决策段）静默回退全文形态——永不注入空块。
	if opts.Layered {
		if lines := decisionPatternsIndexLines(content); len(lines) > 0 {
			return decisionPatternsSystemIndexBlock(opts.Path, lines)
		}
	}
	return decisionPatternsSystemFullBlock(content)
}

// ApplyDecisionPatternsBlock keeps exactly one system-side decision-patterns
// block in the prompt: stale copies (a pooled assembly's stored prompt already
// carries one, possibly with drifted content) are stripped before the fresh
// one is appended. Nothing to inject → prompt returns with stale copies still
// stripped (self-healing) and otherwise byte-identical.
func ApplyDecisionPatternsBlock(prompt string, opts DecisionPatternsSystemOptions) string {
	prompt = decisionPatternsSystemBlockRe.ReplaceAllString(prompt, "")
	block := DecisionPatternsSystemBlock(opts)
	if block == "" {
		return prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return block
	}
	return prompt + "\n\n" + block
}

// decisionPatternsSystemFullBlock frames the file content as a system-prompt
// section (message-tail form 的「用户消息：」前缀框已随 tl2136 退役).
func decisionPatternsSystemFullBlock(content string) string {
	var b strings.Builder
	b.WriteString("<decision-patterns>\n")
	b.WriteString("以下是本工作区沉淀的决策模式（用户确认过的决策边界），处理各类消息时参考遵守；若与用户当前消息的明确指示冲突，以用户当前消息为准。\n\n")
	b.WriteString(content)
	b.WriteString("\n</decision-patterns>")
	return b.String()
}

// decisionPatternsSystemIndexBlock frames the tl1772 index lines with the hard
// instruction: ruling/user-correction messages must read the referenced DP
// full text from the solidified file before replying.
func decisionPatternsSystemIndexBlock(path string, indexLines []string) string {
	var b strings.Builder
	b.WriteString("<decision-patterns>\n")
	b.WriteString("以下是本工作区沉淀的决策模式索引（每行一条：编号 场景关键词→决策一句话）。硬性要求：处理裁决类或用户纠正类消息时，必须先用文件读取工具读取对应 DP 全文（含完整理由/来源）再回复——全文见 ")
	b.WriteString(path)
	b.WriteString("，按行内 DP 编号定位对应条目。若与用户当前消息的明确指示冲突，以用户当前消息为准。\n\n")
	for _, line := range indexLines {
		b.WriteString(line)
		b.WriteString("\n")
	}
	b.WriteString("</decision-patterns>")
	return b.String()
}

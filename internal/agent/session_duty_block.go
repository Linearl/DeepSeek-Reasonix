package agent

import (
	"log/slog"
	"regexp"
	"strings"
	"unicode/utf8"
)

// tl2450：会话职责（purpose/duties）system prompt 注入块。
//
// 职责此前只落通讯录元数据（BranchMeta.Purpose/Duties），靠宿主按相关性召回
// 注入 session-context——召回不中即失效。本文件把职责渲染成 provider 可见的
// system prompt 段，成为每次请求必带的稳定面。
//
// 注入点纪律（tl1741/tl2136 同构硬要求的延伸）：本块只允许在既有 system
// prompt 重组点追加——boot 主路径、memoryReload 闭包（resume 归一化 + 维护
// 收尾统一触发点）、control 的空会话绑定钩子（新会话首轮请求前）。禁止为
// 职责变更新增独立刷新触发器（用户硬口径：旧对话只有既有刷新点才刷新）；
// set_session_purpose 只改元数据，下一次刷新点才生效（快照语义）。
//
// 幂等性照抄 tl2136 先例（ApplyDecisionPatternsBlock）：职责内容可在两次重组
// 之间漂移（用户改职责），剥离不能用精确内容后缀匹配（tl1859 形态），改用
// 标签界定的区域正则，内容无关。无职责可注入 → 仅剥离旧段（自愈）+ 其余
// 逐字节不变——无职责会话的 provider 可见面零变化。

// sessionDutySectionRe matches one whole session-duty block including its
// "\n\n" seam, so re-composition can strip stale copies whose content drifted
// (exact-suffix stripping — the tl1859 collab form — cannot see content
// drift). The block is only ever written by this file's appends at the
// sanctioned assembly points; the model never writes into the system prompt,
// so every match is our own residue.
var sessionDutySectionRe = regexp.MustCompile(`(?s)\n\n<session-duty>.*?</session-duty>`)

// Injection budget caps (tl2450 护栏：强制常开面必须有上限)。职责文本由
// set_session_purpose/桌面弹窗写入，无既有长度门；进 provider 前缀前在此
// 统一封顶，超限截断并留响亮日志（失败模式⑤：静默无日志=必补打点）。
const (
	sessionDutyPurposeMaxRunes  = 2048
	sessionDutyDutyMaxRunes     = 512
	sessionDutyDutiesMaxEntries = 32
	sessionDutyBlockMaxRunes    = 8192
)

// SessionDutySection renders the session-duty system prompt block for one
// transcript path. Fresh read per recomposition (每次重组现读权威源，快照
// 语义：职责变更在下一次刷新点生效，不做每请求实时读)。Returns "" when the
// path is empty, the sidecar is absent, or neither purpose nor duties is
// registered — silent degradation, zero provider-visible change for sessions
// without duties.
func SessionDutySection(sessionPath string) string {
	path := strings.TrimSpace(sessionPath)
	if path == "" {
		return ""
	}
	meta, ok, err := LoadBranchMeta(path)
	if err != nil {
		slog.Warn("agent: session duty meta unreadable; skipping duty injection (tl2450)", "path", path, "err", err)
		return ""
	}
	if !ok {
		return ""
	}
	purpose := sanitizeSessionDutyText(strings.TrimSpace(meta.Purpose))
	duties := make([]string, 0, len(meta.Duties))
	for _, d := range meta.Duties {
		if d = sanitizeSessionDutyText(strings.TrimSpace(d)); d != "" {
			duties = append(duties, d)
		}
	}
	if purpose == "" && len(duties) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<session-duty>\n")
	b.WriteString("以下是宿主为本会话登记的职责（目的 purpose / 职责清单 duties），定义本会话的任务边界与分工；处理本会话的消息时以此作为会话级背景。若与用户当前消息的明确指示冲突，以用户当前消息为准。\n\n")
	if purpose != "" {
		b.WriteString("目的（purpose）：" + truncateSessionDutyRunes(purpose, sessionDutyPurposeMaxRunes) + "\n")
	}
	if len(duties) > 0 {
		b.WriteString("\n职责清单（duties）：\n")
		for i, d := range duties {
			if i >= sessionDutyDutiesMaxEntries {
				b.WriteString("…（其余职责条目超限截断）\n")
				break
			}
			b.WriteString("- " + truncateSessionDutyRunes(d, sessionDutyDutyMaxRunes) + "\n")
		}
	}
	b.WriteString("</session-duty>")
	out := b.String()
	if utf8.RuneCountInString(out) > sessionDutyBlockMaxRunes {
		runes := []rune(out)
		out = string(runes[:sessionDutyBlockMaxRunes]) + "…</session-duty>"
		slog.Warn("agent: session duty block exceeded the injection cap and was truncated (tl2450)",
			"path", path, "runes", utf8.RuneCountInString(out), "cap", sessionDutyBlockMaxRunes)
	}
	return out
}

// ApplySessionDutySection keeps exactly one session-duty block in the prompt:
// stale copies (a pooled assembly's stored prompt may carry another
// conversation's duty — the runtime assembly pool is keyed per model/effort,
// not per conversation) are stripped before the fresh one is appended. An
// empty section strips only: sessions without duties keep their prompt
// byte-identical (off = zero behaviour, 铁律 2).
func ApplySessionDutySection(prompt, section string) string {
	prompt = sessionDutySectionRe.ReplaceAllString(prompt, "")
	if section == "" {
		return prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return section
	}
	return prompt + "\n\n" + section
}

// sanitizeSessionDutyText removes the block's own tag literals from user
// authored content, so a purpose/duty containing "</session-duty>" cannot
// break the delimited strip (the residue would survive every re-composition).
func sanitizeSessionDutyText(s string) string {
	s = strings.ReplaceAll(s, "<session-duty>", "")
	return strings.ReplaceAll(s, "</session-duty>", "")
}

// truncateSessionDutyRunes caps one text field at max runes, appending a
// visible truncation marker instead of silently cutting (失败模式⑤).
func truncateSessionDutyRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	slog.Warn("agent: session duty text truncated at the injection cap (tl2450)", "runes", len(runes), "cap", max)
	return string(runes[:max]) + "…（超限截断）"
}

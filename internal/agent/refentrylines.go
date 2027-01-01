package agent

// 编号引用条目行排除（tl2414）：标题取材/列表摘要的来源过滤，剥除 tl2409
// 批A 发送组装前置的 `{N} ` 条目行；消息数据与 A30 剥离函数零改动。识别
// 口径与 locales 三语模板对齐（守护测试读 locales 源文件钉漂移）。

import (
	"regexp"
	"strings"
)

// referenceEntrySessionPointerPrefixes：会话指针条目行的三语固定前缀
// （locales composer.sessionPointerEntry 系四键共用的行首文案）。
var referenceEntrySessionPointerPrefixes = []string{
	"[会话指针] ",            // zh-CN
	"[會話指標] ",            // zh-TW
	"[Session pointer] ", // en
}

// numberedEntryLinePrefixRe：条目行编号前缀。要求前导编号后至少一个空白
// （发送组装恒为 `{N} ` 带空格；正文句中 {N} 无行首位置天然不命中）。
var numberedEntryLinePrefixRe = regexp.MustCompile(`^\{[1-9][0-9]*\}[ \t]+`)

// StripNumberedReferenceEntryLines 删除文本中的编号引用条目行，其余字节
// 原样保留。仅用于标题取材/列表摘要等展示来源；不改会话数据。
func StripNumberedReferenceEntryLines(text string) string {
	if !textMayContainReferenceEntryLines(text) {
		return text
	}
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	removed := false
	for _, line := range lines {
		if IsNumberedReferenceEntryLine(line) {
			removed = true
			continue
		}
		kept = append(kept, line)
	}
	if !removed {
		return text
	}
	return strings.Join(kept, "\n")
}

// textMayContainReferenceEntryLines：廉价短路——无 `{` 且无会话指针子串时
// 原样返回。纯函数无状态，快路径失败自动降级为全量行扫描，无独立故障面。
func textMayContainReferenceEntryLines(text string) bool {
	if strings.Contains(text, "{") {
		return true
	}
	for _, p := range referenceEntrySessionPointerPrefixes {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}

// IsNumberedReferenceEntryLine 判定单行是否编号引用条目行（整行判定：
// 句中 {N} 永不命中；含 {N} 的正文句不误伤）。裸行只认会话指针强前缀。
func IsNumberedReferenceEntryLine(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	if loc := numberedEntryLinePrefixRe.FindStringIndex(line); loc != nil {
		return isNumberedReferenceEntryBody(line[loc[1]:])
	}
	for _, p := range referenceEntrySessionPointerPrefixes {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

// isNumberedReferenceEntryBody 判定剥掉 `{N} ` 前缀后的行体是否条目模板
// 文案。分支顺序=先具体后一般，各分支与 locales 模板一一对应。
func isNumberedReferenceEntryBody(body string) bool {
	body = strings.TrimSpace(body)
	if body == "" {
		return false
	}
	// composer.sessionPointerEntry*（三语会话指针，强前缀）
	for _, p := range referenceEntrySessionPointerPrefixes {
		if strings.HasPrefix(body, p) {
			return true
		}
	}
	// composer.referenceEntryProjectGroup：项目分组「x」/專案分組「x」/
	// Project group "x"
	for _, p := range []string{"项目分组「", "專案分組「"} {
		if strings.HasPrefix(body, p) && strings.HasSuffix(body, "」") {
			return true
		}
	}
	if strings.HasPrefix(body, `Project group "`) && strings.HasSuffix(body, `"`) {
		return true
	}
	// composer.referenceEntryTopicGroupNoProject：分组「x」/分組「x」/
	// Group "x" 或 Group "x" of project y
	for _, p := range []string{"分组「", "分組「"} {
		if strings.HasPrefix(body, p) && strings.HasSuffix(body, "」") {
			return true
		}
	}
	if strings.HasPrefix(body, `Group "`) &&
		(strings.HasSuffix(body, `"`) || strings.Contains(body, `" of project `)) {
		return true
	}
	// composer.referenceEntryTopicGroup：项目 x 的分组「y」/專案 x 的分組「y」
	for _, p := range []string{"项目 ", "專案 "} {
		if strings.HasPrefix(body, p) && strings.HasSuffix(body, "」") &&
			(strings.Contains(body, "的分组「") || strings.Contains(body, "的分組「")) {
			return true
		}
	}
	// composer.referenceEntryProject（带 root）：括号内须含路径分隔符，
	// 普通「计划（草案）」不误伤；无 root 裸形态不识别（正文不可区分）。
	for _, p := range []string{"项目 ", "專案 "} {
		if strings.HasPrefix(body, p) && strings.HasSuffix(body, "）") {
			if i := strings.LastIndex(body, "（"); i >= 0 && strings.ContainsAny(body[i:], "\\/") {
				return true
			}
		}
	}
	if strings.HasPrefix(body, "Project ") && strings.HasSuffix(body, ")") {
		if i := strings.LastIndex(body, "("); i >= 0 && strings.ContainsAny(body[i:], "\\/") {
			return true
		}
	}
	return false
}

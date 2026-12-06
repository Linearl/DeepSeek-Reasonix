package session

import (
	"strings"
	"time"
)

// session_display_label.go — tl1330/tl1076 显示标签纯段（tl2011 波3a C2 抽取；
// 分层归属=域服务。App 侧 locale 依赖两方法（recoveredSessionLabelSuffix/
// sessionDisplayLabelForPath）留根 session_display_label.go，经垫片消费本件）。

// SessionDisplayLabelMaxRunes caps the prose candidates. Matches the clamp
// sessionEventsDisplayTitle has used since tl1076, so every fallback label in
// the app truncates at the same width.
const SessionDisplayLabelMaxRunes = 40 // 迁移前根侧同名字面量 40，零改动

// TruncateSessionDisplayLabel clamps one prose candidate to the shared width.
func TruncateSessionDisplayLabel(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) > SessionDisplayLabelMaxRunes {
		return string(runes[:SessionDisplayLabelMaxRunes]) + "…"
	}
	return text
}

// SessionStampLabelFromBase carves "0927 03:00" out of a transcript name that
// follows the "<20060102-1504...>..." stamp convention. Every name
// NewSessionPath mints (and every recovery fork of one — the stem keeps the
// stamp prefix) parses; anything else yields "" and the caller moves on to
// the next candidate. Extracted from sessionEventsDisplayTitle so every
// fallback label shares one implementation.
func SessionStampLabelFromBase(base string) string {
	base = strings.TrimSpace(base)
	if len(base) >= 13 {
		if _, err := time.Parse("20060102-1504", base[:13]); err == nil {
			return base[:8] + " " + base[9:11] + ":" + base[11:13]
		}
	}
	return ""
}

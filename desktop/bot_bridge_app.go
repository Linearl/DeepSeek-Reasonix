package main

import (
	"reasonix/desktop/internal/desktop/botapp"
	"strings"

	"reasonix/internal/bot"
	"reasonix/internal/config"
)

// 本文件是 botBridgeHub 对 App 的全部胶水：会话枚举（含后台 detached）、
// 按 tab 寻址的审批/问答/驱动、transcript 公告、订阅持久化。

















func bridgeRoutesFromConfig(watchers []config.BotDesktopWatcherConfig) []bot.DesktopWatchRoute {
	routes := make([]bot.DesktopWatchRoute, 0, len(watchers))
	for _, w := range watchers {
		routes = append(routes, bot.DesktopWatchRoute{
			Platform:     bot.Platform(strings.TrimSpace(w.Platform)),
			ConnectionID: strings.TrimSpace(w.ConnectionID),
			Domain:       strings.TrimSpace(w.Domain),
			ChatType:     bot.ChatType(strings.TrimSpace(w.ChatType)),
			ChatID:       strings.TrimSpace(w.ChatID),
		})
	}
	return routes
}

// botAnswersFromBridge 把桥接的包内 Answer 转回回合问答写入类型（tl2009）。
func botAnswersFromBridge(answers []botapp.Answer) []QuestionAnswer {
	out := make([]QuestionAnswer, 0, len(answers))
	for _, an := range answers {
		out = append(out, QuestionAnswer{QuestionID: an.QuestionID, Selected: an.Selected})
	}
	return out
}

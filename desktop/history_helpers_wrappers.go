package main

// history_helpers_wrappers.go — tl2010e 共用纯助手 main 侧壳（真源在 tabcore 导出面）。

import (
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/provider"
)

func parseHistoryToolArgs(args string) map[string]any { return tabcore.ParseHistoryToolArgs(args) }

func historyArgString(args map[string]any, key string) string {
	return tabcore.HistoryArgString(args, key)
}

func clipSingleLine(s string, max int) string { return tabcore.ClipSingleLine(s, max) }

func clipStringBytes(s string, max int) string { return tabcore.ClipStringBytes(s, max) }

func cloneDecisionReceipt(in *provider.DecisionReceipt) *provider.DecisionReceipt {
	return tabcore.CloneDecisionReceipt(in)
}

func firstNonEmpty(values ...string) string { return tabcore.FirstNonEmpty(values...) }

func historyToolSubject(name, args string) string { return tabcore.HistoryToolSubject(name, args) }

func historyToolSummary(name, args, output string) string {
	return tabcore.HistoryToolSummary(name, args, output)
}

func clipHistoryToolPreview(s string) string { return tabcore.ClipHistoryToolPreview(s) }

// stats_binding_app.go — 用量统计面板的绑定壳（tl2009 合并随件恢复）。
// A 批 tl1942a s2b 把实现下沉 internal/desktop/appstats 时壳被漏删，
// 前端 UsageStatsPanel 的 app.UsageStats 在真机不存在（面板断，出包门禁
// bridge-signatures 以死契约拦下）。
package main

import (
	"reasonix/desktop/internal/desktop/appstats"
)

// UsageStats 用量统计面板聚合（前端 UsageStatsPanel；appstats 纯函数包）。
func (a *App) UsageStats(req appstats.UsageStatsRequest) (appstats.UsageStatsRange, error) {
	return appstats.UsageStats(req)
}

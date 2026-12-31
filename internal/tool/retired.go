package tool

// RetiredTools records tools that were removed from the registry and must
// never reappear on the provider-visible or suggestion surface (tl2192).
//
// Before tl2192, retiring a tool only deleted its registration and noted the
// retirement in docs/TOOL_CONTRACT.md — there was no machine-readable list,
// so stale suggestion surfaces (route guidance templates, suggestion word
// lists) kept referencing the ghost tool with nothing to catch the drift
// (双真相源腐化：建议表与注册表各自为政). This map is the retirement SSOT:
//
//   - scripts/check-route-suggestion-tools.mjs parses it as the retired-name
//     list and fails when a suggestion-surface template names a retired tool.
//   - The provider-visible surface is separately guarded by boot tests that
//     assert retired names never appear in captured provider requests.
//
// Maintenance discipline: when retiring a tool, delete its registration and
// add a row here in the same commit with a one-line reason and the judging
// document reference. Never remove a row just because the surface is clean —
// the list is what keeps it clean.
var RetiredTools = map[string]string{
	// Unregistered long before tl2192; source connection is handled on demand
	// by the use_capability proxy. Judging reference: docs/TOOL_CONTRACT.md
	// ("The retired connect_tool_source path is no longer registered.").
	"connect_tool_source": "已退役不再注册；源连接经 use_capability 代理按需完成（TOOL_CONTRACT.md）",
	"tool_recovery":       "随恢复闸门退役，宿主不再注册该诊断工具（tl482）",
}

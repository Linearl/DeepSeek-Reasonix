package agent

// tl2168 repair-on-load 误伤活回合的判定面：在途=视图级修复 / 无 marker=照旧持久化。
//
// 事故（20261211 凌晨，调研员1 会话 20260923-045044-collab，desktop.log.2）：
// 活回合两个工具 call 已落盘、result 未回；并发 load 读回后 normalize 把在途
// call 视图级误判为「中断残留」，捏造 2 个占位 result（pre=109→post=111）→
// normalizedDirty → repairPending 禁 appendOnly 强制全量重写（save.go mode=1）
// → 重写把占位写上盘、覆盖活写者的追加 → 反复修复不收敛（tl2103 守卫
// 01:05/01:37 两跳闸）→ 活回合挂死 → marker 悬挂 → 超龄回收。全链日志留存：
// docs/reasonix/issues/reports/tl2168-repair误伤活回合-日志现场留存-20261211.log
//
// 判定口径（两种残留的区分）：载入时刻 sidecar 里 in-flight marker 尚在 =
// 有写者声明回合在途。此时 load 期修复降级为**视图级（view-only）**——
// Session.normalizedViewOnly 置位：
//   - 占位保留在 Messages（并发读者必须看到在途 call 为 unknown 态 result——
//     control 包 TestToolCheckpointSurvivesReloadWhileNextWriterRuns 钉死的
//     既有契约；save.go checkSnapshotWrite 的 rawMessages fallback 注释亦
//     明说 load 期占位是预期形态、由保存侧超脱）；
//   - 但 repairPending 不武装（save.go：unchanged 快照回归 no-op，毒根=
//     「把占位写上盘的全量重写」被拔除）、appendOnly 保持关（捏造视图不得
//     为磁盘日志索引追加）、tl2103 熔断不计数（视图级修复按设计每次 load
//     重复且幂等，不是不收敛故障）。
//
// 无 marker（真崩溃残留）走原路：dirty+repairPending 照旧，下一次 Save 全量
// 重写把占位落盘防丢——旧语义零变化。
//
// 刻意不做超龄/存活判定：marker 年龄与终止语义归 tl1500 刀③ recovery
// （control 层生命周期机器，2h 上限与其打点都在彼处）；本件只读 marker
// 存在性、不改生命周期——不在 agent 侧复制阈值（双真相源禁令）。悬挂超龄
// marker 由 recovery 清除，其后下一 load 恢复为真崩溃残留照旧修复并落盘
// 收敛（session_load_tl2168_test.go T5 钉住该收敛组合）。
//
// 视图契约的 provider 重放不依赖 load 时占位：provider 三通道发送前
// SanitizeToolPairing 必配对未答 call（openai.go:860 / anthropic
// message_input.go:32 / responses responses.go:363）；load 期占位服务的是
// 读者视图（UI 在途态可见）与保存侧 raw-fallback 的正确分类。
//
// non-goals：不改 tl2103 熔断逻辑（其观察期照旧）；不改 marker 生命周期；
// 不改 provider normalize 规则面（tl1969 manifest 未动）；不改「占位+真
// result 并存」的既有合成写形态（捏造视图持有者带新内容保存时会落占位——
// 修复前即如此，超出本件范围）。
func sessionInFlightTurnMarkerPresent(path string) bool {
	if path == "" {
		return false
	}
	meta, ok, err := LoadBranchMeta(path)
	if err != nil || !ok {
		// 读取失败按无 marker 处理：退回原路径（照旧持久化修复），不在读路径上引入新失败面。
		return false
	}
	return meta.InFlightTurn != nil
}

package agent

// tl2168 repair-on-load 误伤活回合的判定面：在途跳过 / 崩溃残留照旧。
//
// 事故（20261211 凌晨，调研员1 会话 20260923-045044-collab，desktop.log.2）：
// 活回合两个工具 call 已落盘、result 未回；并发 load 读回后 normalize 把在途
// call 视图级误判为「中断残留」，捏造 2 个占位 result（pre=109→post=111）→
// normalizedDirty → repairPending 禁 appendOnly 强制全量重写（save.go mode=1）
// → 占位与真 result 冲突 + 重写与追加写抢锁 → 反复修复不收敛（tl2103 守卫
// 01:05/01:37 两跳闸）→ 活回合挂死 → marker 悬挂 → 超龄回收。全链日志留存：
// docs/reasonix/issues/reports/tl2168-repair误伤活回合-日志现场留存-20261211.log
//
// 判定口径（两种残留的区分）：载入时刻 sidecar 里 in-flight marker 尚在 =
// 有写者声明回合在途。载入视图是旁观者，不得替在途写者捏造它马上要真答的
// result——跳过本次修复、保留裸视图，等真 result 回来经追加写落盘。无 marker
// （真崩溃残留）照旧捏占位防丢，旧语义零变化。
//
// 刻意不做超龄/存活判定：marker 年龄与终止语义归 tl1500 刀③ recovery
// （control 层生命周期机器，2h 上限与其打点都在彼处）；本件只读 marker
// 存在性、不改生命周期。悬挂超龄 marker 由 recovery 清除，其后下一 load 恢复
// 照旧修复——该收敛组合由 session_load_tl2168_test.go T4 钉住。
//
// 重放正确性不依赖 load 时占位：provider 三通道发送前 SanitizeToolPairing
// 必配对未答 call（openai.go:860 / anthropic message_input.go:32 / responses
// responses.go:363），占位捏造只是持久化卫生；跳过只推迟落盘时点，不改变
// provider 可见字节。
//
// non-goals：不改 tl2103 熔断（其观察期照旧）；不改 marker 生命周期；不改
// provider normalize 规则面（tl1969 manifest 未动）。
func sessionInFlightTurnMarkerPresent(path string) bool {
	if path == "" {
		return false
	}
	meta, ok, err := LoadBranchMeta(path)
	if err != nil || !ok {
		// 读取失败按无 marker 处理：退回今日行为（照旧修复），不在读路径上引入新失败面。
		return false
	}
	return meta.InFlightTurn != nil
}

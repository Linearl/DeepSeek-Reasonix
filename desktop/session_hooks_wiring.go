// session_hooks_wiring.go — tl2011 分包批次 D 随件：session 域服务宿主回调装配点。
//
// 分层归属=装配（D14 允许的两类之一；G 批壳收拢时并入 app.go 装配段）。
// nil 语义：包内裸测试未装配=无宿主降级跳过（tl2010e sink-hook 先例）；main 包
// （生产与包级测试）经本 init 恒装，行为与迁移前逐字一致。
package main

import "reasonix/desktop/internal/desktop/session"

func init() {
	session.SetHostHooks(invalidateTopicDirMarkers,
		invalidateTopicSessionIndexForPath, removeSessionOwnedResidue)
	session.SetTitleReaderHooks(readFileWithTimeout)
	session.SetSessionMetaPredicates(sessionInfoIsAutomaticRecovery, sessionInfoIsUnmodifiedRecoveryCopy)
	session.SetSessionRuntimeKeyFn(sessionRuntimeKey)
	session.SetControllerApplyHooks(applyTabModeToController, applyTabToolApprovalModeToController, applyTabQualityFloorToController)
	session.SetTabCurrentSessionPathFn(tabCurrentSessionPath)
	session.SetTabStopTakeoverRequestWatcherFn(tabStopTakeoverRequestWatcher)
	session.SetTabAdoptSessionLeaseFn(tabAdoptSessionLease)
	session.SetUserFacingSessionLeaseErrorFn(userFacingSessionLeaseError)
}

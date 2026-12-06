package main

// session_entity_liveness_shells.go — tl1367 受理链前置守卫壳（tl2011 波3a C3：
// 判定域迁包，App 锁纪律面留壳——锁获取点不进域服务，评估报告 §6-2 铁律）。
import "reasonix/desktop/internal/desktop/session"

// errSessionDisconnected 别名共享不可变哨兵值（消费面零改动）。
var errSessionDisconnected = session.ErrSessionDisconnected

// sessionEntityAdmissionErrForTab 是受理链的前置实体校验（方向③）：tab 处于
// 断开态时返回断开哨兵错误。调用方已把 tab 解析出来；本检查排在其它前置检查
// 之前，保证查无提交先拿到断开文案而不是静默降级。
func (a *App) sessionEntityAdmissionErrForTab(tab *WorkspaceTab) error {
	if tab == nil {
		return nil
	}
	a.mu.RLock()
	disconnected := session.TabSessionDisconnected(tab)
	a.mu.RUnlock()
	if disconnected {
		return errSessionDisconnected
	}
	return nil
}

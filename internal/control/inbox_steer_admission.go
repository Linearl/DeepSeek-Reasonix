package control

// tl2652 · steer 准入单一判据：本文件是「把一条引导注入精确当轮」生命周期
// 判定的全仓唯一实现点，lenient/strict 两条控制器入口都必须经
// admitExactTurnSteer 评估；两语义契约与破坏即红口径见下方各 decl 的文档注释。

// steerAdmissionMode is the explicit parameter carrying the two product
// semantics（tl2485 r2 × tl2515/tl2507 §D，用户 20270101 拍板两条并存；同族
// 第 6 次分裂就此收敛为显式参数）：
//
//   - lenient（本地桌面）：当轮失效 → 降级 queued_followup 由轮末泵派发
//     （tl1303/tl1393：静默换轮也不丢字）；退出窗口内 agent 仍在消费引导时
//     放行（任务461-P9 SteerRunActive）；finishing/canceling/interrupting
//     不单独设闸，其余风险由「降级不丢字」兜住。
//   - strict（跨端网关）：静默降级 = 伪造「进了当前轮」的意图（tl2515/
//     tl2518）。只认 running 闸，拆毁闸（finishing/canceling/interrupting）
//     任一开启即拒；失效一律 coded 拒收（ErrInboxSessionChanged，拒绝即
//     终局不转投，桌面桥接 steer_not_running/steer_target_changed）。
type steerAdmissionMode int

const (
	// steerAdmissionLenient = 本地桌面语义（tl2485 r2）：当轮失效不猜、不丢
	// 字，降级 queued_followup 由轮末泵派发；退出窗口凭 SteerRunActive 放行。
	steerAdmissionLenient steerAdmissionMode = iota
	// steerAdmissionStrict = 跨端网关语义（tl2515/tl2507 §D）：只认 running
	// 闸，拆毁闸任一开启即拒；失效 coded 拒收，绝不静默换语义。
	steerAdmissionStrict
)

// steerRejectionReason is the failure attribution shared by both entries —
// 同一套归因枚举喂两条入口，错误码与归因不再各写一份。
type steerRejectionReason int

const (
	steerAdmitOK              steerRejectionReason = iota
	steerRejectSessionChanged                      // 会话路径 ≠ 预期（跨端目标围栏③；仅 strict 携带预期）
	steerRejectClosed                              // controller 已关闭
	steerRejectRotating                            // 会话轮换中
	steerRejectFinishing                           // 收尾闸未关（TurnDone fan-out 窗口；strict 专属闸）
	steerRejectCanceling                           // 取消进行中（strict 专属闸）
	steerRejectInterrupting                        // 停止升级进行中（strict 专属闸）
	steerRejectNotRunning                          // lenient：running 与 SteerRunActive 均否；strict：!running
	steerRejectNoExecutor                          // 执行器缺失
	steerRejectNoLedger                            // 回合账本缺失（仅围栏面需要账本）
	steerRejectTurnEnded                           // 账本活跃回合 ≠ turnID（换轮/回合已结束）
)

func (r steerRejectionReason) String() string {
	switch r {
	case steerAdmitOK:
		return "admit"
	case steerRejectSessionChanged:
		return "session_changed"
	case steerRejectClosed:
		return "closed"
	case steerRejectRotating:
		return "rotating"
	case steerRejectFinishing:
		return "finishing"
	case steerRejectCanceling:
		return "canceling"
	case steerRejectInterrupting:
		return "interrupting"
	case steerRejectNotRunning:
		return "not_running"
	case steerRejectNoExecutor:
		return "no_executor"
	case steerRejectNoLedger:
		return "no_ledger"
	case steerRejectTurnEnded:
		return "turn_ended"
	default:
		return "unknown"
	}
}

// steerAdmissionVerdict is the predicate outcome: Injectable = 可以尝试注入
// 执行器；Reason = 失败归因（Injectable=false 时必非 OK）。
type steerAdmissionVerdict struct {
	Injectable bool
	Reason     steerRejectionReason
}

// admitExactTurnSteer evaluates THE single exact-turn steer admission
// predicate. Caller holds c.mu（两入口既有评估点都在 c.mu 下；内部只有
// turnEventLedger 的 RLock 读与 executor 的 steerMu 读，无新增锁序）。
//
// 破坏即红对偶：任一侧 degrade 语义被改回去（lenient 变 strict 或反之），
// inbox_steer_admission_tl2652_test.go 的对照钉必红；tl2507 §D「删除回合校验
// 后测试必须失败」由 TestStrictSteerAdmissionTL2507 沿用。判据复用口径：
// grep 准入生命周期判据除本函数外零直接实现；信封能力闸（steerImagesInjectable
// /canSteerEnvelope）、/compact 判读（parseCompactCommand）与轮末泵派发闸
// 是各自独立决策点，不属本判据。turnID == "" 仅限 legacy 无围栏兼容面
// （TryEnqueueAndSteer：bot/cli/acp/collab）；expectedSessionPath 仅跨端
// strict 携带（目标围栏③），本地同进程入口传 ""（身份由同标签自证）。
func (c *Controller) admitExactTurnSteer(turnID, expectedSessionPath string, mode steerAdmissionMode) steerAdmissionVerdict {
	reject := func(r steerRejectionReason) steerAdmissionVerdict {
		return steerAdmissionVerdict{Reason: r}
	}
	if expectedSessionPath != "" && c.sessionPath != expectedSessionPath {
		return reject(steerRejectSessionChanged)
	}
	if c.closed {
		return reject(steerRejectClosed)
	}
	if c.rotating {
		return reject(steerRejectRotating)
	}
	if mode == steerAdmissionStrict {
		// 拆毁闸（strict 专属）：收尾窗（turn body 已返回、TurnDone fan-out
		// 未关）、取消、停止升级任一进行中，轮即将消亡或已被取消——一律拒绝。
		if c.finishing {
			return reject(steerRejectFinishing)
		}
		if c.canceling {
			return reject(steerRejectCanceling)
		}
		if c.interrupting {
			return reject(steerRejectInterrupting)
		}
		if !c.running {
			return reject(steerRejectNotRunning)
		}
	} else {
		// 任务461-P9（lenient 专属）：本地面接受 executor 自己的 live 信号
		// ——退出窗口内 agent 仍在消费引导时照常注入，降级面的其余风险由
		// 轮末泵兜住（不丢字底线）。
		if !c.running && !(c.executor != nil && c.executor.SteerRunActive()) {
			return reject(steerRejectNotRunning)
		}
	}
	if c.executor == nil {
		return reject(steerRejectNoExecutor)
	}
	if turnID != "" {
		ledger := c.turnEventLedger()
		if ledger == nil {
			return reject(steerRejectNoLedger)
		}
		if ledger.ActiveTurnID() != turnID {
			return reject(steerRejectTurnEnded)
		}
	}
	return steerAdmissionVerdict{Injectable: true, Reason: steerAdmitOK}
}

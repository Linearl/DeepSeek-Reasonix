package contracts

import "reasonix/internal/store"

// 会话事件日志文件名后缀，转发自 store（真相源仍在实现包）。
const (
	SessionEventLogSuffix    = store.SessionEventLogSuffix
	SessionEventLogZstSuffix = store.SessionEventLogZstSuffix
)

// SessionLayout 是前端消费的会话文件布局契约：会话附属文件路径、
// transcript 文件名协议与远程 serve 端口/令牌文件名。前端不直接
// import store。
type SessionLayout interface {
	// IsSessionTranscriptName 判断 name 是否为会话 transcript 文件名。
	IsSessionTranscriptName(name string) bool
	// SessionCheckpointDir 返回会话检查点目录。
	SessionCheckpointDir(sessionPath string) string
	// SessionRecoveryState 返回会话恢复状态文件路径。
	SessionRecoveryState(sessionPath string) string
	// SessionEventLog 返回会话事件日志路径。
	SessionEventLog(sessionPath string) string
	// SessionLeaseInfo 返回会话租约信息文件路径。
	SessionLeaseInfo(sessionPath string) string
	// SessionLeaseLock 返回会话租约锁文件路径。
	SessionLeaseLock(sessionPath string) string
	// RemoteServePortName 返回远程 serve 端口文件名。
	RemoteServePortName(slug string) string
	// RemoteServeTokenName 返回远程 serve 共享令牌文件名。
	RemoteServeTokenName(slug string) string
}

// storeLayout 把 store 包级路径函数适配成 SessionLayout。
type storeLayout struct{}

func (storeLayout) IsSessionTranscriptName(name string) bool {
	return store.IsSessionTranscriptName(name)
}

func (storeLayout) SessionCheckpointDir(sessionPath string) string {
	return store.SessionCheckpointDir(sessionPath)
}

func (storeLayout) SessionRecoveryState(sessionPath string) string {
	return store.SessionRecoveryState(sessionPath)
}

func (storeLayout) SessionEventLog(sessionPath string) string {
	return store.SessionEventLog(sessionPath)
}

func (storeLayout) SessionLeaseInfo(sessionPath string) string {
	return store.SessionLeaseInfo(sessionPath)
}

func (storeLayout) SessionLeaseLock(sessionPath string) string {
	return store.SessionLeaseLock(sessionPath)
}

func (storeLayout) RemoteServePortName(slug string) string {
	return store.RemoteServePortName(slug)
}

func (storeLayout) RemoteServeTokenName(slug string) string {
	return store.RemoteServeTokenName(slug)
}

// Sessions 是进程内默认会话布局契约实现；装配与测试可整体替换
// （替换须在测试内 defer 还原）。
var Sessions SessionLayout = storeLayout{}

package heartbeat

import (
	"time"

	"reasonix/internal/event"
)

// timeNow is the engine's single clock-reading point (tl2391 replay evidence):
// production value = time.Now, byte-for-byte identical behavior; the miss
// replay test (heartbeat_miss_replay_test.go) swaps it wholesale so Tick's due
// check, LastRunAt stamping and charge timestamps land on a fixed-timezone
// replay axis. Package var, same "tests may compress" contract as
// ControllerWaitTimeout; rollback = restore time.Now at the call sites.
var timeNow = time.Now

// Host 是引擎对 App 侧能力的唯一依赖面（tl2009 分包批次 B 注入）。
//
// 迁移前引擎持 `app *App` 直接调用 main 包方法/字段；迁移后 main 在
// newHeartbeatEngine 装配处用闭包填满本结构（见根 heartbeat.go）。字段与
// 迁移前的 App 成员一一对应，语义零变更：
//   - CreateTopic / MarkTopicOrigin / TopicDeleted / TopicTabVisible /
//     RestoreTopicOrigin / TopicIsShell / TopicRegistered /
//     TopicHasSessionFile / KnownSessionDirs —— topic 域与 session 目录面
//     （C/F1 批锚定状态，宿主侧实现）；
//   - OpenXxxTab / CtrlByTabID / TabBuildDone / TabControllerWaitReason /
//     DeferPark / ParkTabAsDetachedOwned / ArmDetachedTurnWallClock /
//     SubmitTurn / SetToolApprovalMode / PinToolApprovalMode /
//     SetModelForTab / SetGoalForTab / ClearGoalForTopic / TrashTopicForce /
//     BotForwarderForTab —— tab 控制器与回合提交面（C 批 tabcore 前的宿主
//     侧实现）；
//   - CountHistorySessions / NormalizeWorkspaceScope —— 纯查询宿主面。
//
// nil Host = 未装配引擎（测试裸构造）：引擎按「无宿主」降级运行，与迁移前
// newHeartbeatEngine(nil) 的 nil-app 语义逐字段对应。
type Host struct {
	CreateTopic              func(scope, workspaceRoot, title string) (topicID string, err error)
	MarkTopicOrigin          func(workspaceRoot, topicID, origin, taskID string) error
	TopicDeleted             func(topicID string) bool
	TopicTabVisible          func(scope, workspaceRoot, topicID string) bool
	TopicIsShell             func(topicID, workspaceRoot string) bool
	TopicRegistered          func(topicID string) bool
	TopicHasSessionFile      func(topicID string) bool
	KnownSessionDirs         func() []string
	SessionStatsForTopic     func(topicID string) (HeartbeatSessionStats, bool)
	NormalizeWorkspaceScope  func(scope, workspaceRoot string) (string, string)
	OpenHeartbeatTab         func(scope, workspaceRoot, topicID string) (tabID string, err error)
	OpenProjectTab           func(workspaceRoot, topicID string) (tabID string, err error)
	OpenGlobalTab            func(topicID string) (tabID string, err error)
	CtrlByTabID              func(tabID string) RuntimeStatus
	TabBuildDone             func(tabID string) chan struct{}
	TabControllerWaitReason  func(tabID string) string
	DeferPark                func(tabID string)
	ParkTabAsDetachedOwned   func(tabID string) error
	ArmDetachedTurnWallClock func(taskID, tabID string, ctrl RuntimeStatus)
	SubmitTurn               func(tabID, prompt string, sink event.Sink) bool
	SetToolApprovalMode      func(tabID, mode string)
	PinToolApprovalMode      func(tabID, mode string)
	SetModelForTab           func(tabID, ref string) error
	SetGoalForTab            func(tabID, goal string) error
	ClearGoalForTopic        func(topicID string)
	TrashTopicForce          func(topicID string) error
	CountHistorySessions     func(taskTitle string) int
	BotForwarderForTab       func(tabID string) event.Sink
}

// NewEngine 构造一台未启动的引擎。host 可为 nil（测试裸构造），等价于迁移
// 前 newHeartbeatEngine(nil)。
func NewEngine(host *Host) *HeartbeatEngine {
	return &HeartbeatEngine{
		host:          host,
		done:          make(chan struct{}),
		PendingTopics: make(map[string]PendingTopic),
		runningTasks:  make(map[string]struct{}),
	}
}

// topicDeleted 解析宿主的墓碑判问；无宿主 = 无墓碑（隔离目录下与迁移前
// topicDeletedTombstoned 的常规读数一致）。
func (e *HeartbeatEngine) topicDeleted(topicID string) bool {
	return e.host != nil && e.host.TopicDeleted != nil && e.host.TopicDeleted(topicID)
}

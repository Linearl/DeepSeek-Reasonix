package main

import (
	"errors"
	"sync"
	"time"

	"reasonix/internal/agent"
)

// 任务 1011：桌面宿主的自愈接线与健康面板后端。
//
//   - 启动时注入 control.SetSessionSelfHealGate（开关每次现读，设置页翻转
//     即时生效，无需重启）；
//   - 启动后台扫描最近会话（检测路 2）：只读健康检查，异常会话进缓存并发
//     runtime 事件给前端徽标；闭合会话绝不自动改数据——修复发生在用户打开
//     该会话（控制层）或设置页面板手动触发；
//   - 需求 E：设置页「工作阶段版本与副本」面板的 v3 heads 分区——列出多
//     head 会话的 head 读数（kind/messages/turns/last_activity/preview、
//     当前选中与「更长且更新」建议），选择/切换复用 chooseSessionHead 的
//     既有通路，操作前预览复用链预览。

// sessionHealthScanStartupDelay 让启动扫描避开进程最忙的首屏窗口。
const sessionHealthScanStartupDelay = 20 * time.Second

// sessionHealthScanFreshWindow 只扫最近活动的会话：更旧的会话等用户自己
// 打开时再查（打开路径全覆盖），启动扫描不为冰柜里的历史付重放成本。
const sessionHealthScanFreshWindow = 48 * time.Hour

// sessionHealthScanMaxSessions 是一轮扫描的重放上限——最坏情况下的磁盘
// 成本封顶，超出部分留给下一轮/打开路径。
const sessionHealthScanMaxSessions = 40

// SessionHealthFindingView is one flagged conversation for the GUI badge and
// the health panel.
type SessionHealthFindingView struct {
	Path        string   `json:"path"`
	Label       string   `json:"label"`
	Codes       []string `json:"codes"`
	Detail      string   `json:"detail"`
	Healed      bool     `json:"healed,omitempty"`
	SuggestHead string   `json:"suggestHead,omitempty"`
}

// sessionHealthFindings 是启动扫描的最近一轮结果（按 path 去重）。
var sessionHealthFindings = struct {
	sync.Mutex
	byPath map[string]SessionHealthFindingView
	round  int64
}{byPath: map[string]SessionHealthFindingView{}}













// SessionVersionGroupView is one multi-head conversation for the 需求 E
// panel section: the v3 events-log heads with their readings.
type SessionVersionGroupView struct {
	MainPath  string              `json:"mainPath"`
	MainLabel string              `json:"mainLabel"`
	Directory string              `json:"directory"`
	HeadCount int                 `json:"headCount"`
	Selected  string              `json:"selected"`
	Suggest   string              `json:"suggest,omitempty"`
	Heads     []agent.SessionHead `json:"heads"`
}









// errSelfHealPathInvalid refuses paths outside the known session directories:
// the heal writes only where sessions live.
var errSelfHealPathInvalid = errors.New("session path is outside the known session directories")



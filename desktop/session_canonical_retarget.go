package main

import (
	"runtime"
	"strings"
	"time"

	"reasonix/internal/topicregistry"
)



// openSessionAuthorityVerdict 是打开漏斗一次裁决的完整读数（tl1415h 刀①）。
// 字段口径对齐取证报告 Q1/Q3 的逐门走查：filed=投影行在册；groupReady=组界定
// 成立（recoveryTopicHasGroup——它被目录 reconcile 建立，是权威#3 的时序前
// 提）；authority/authorityKind=权威#2（catalog filing）或权威#3（meta 旗标）
// 的命中；windowReady=false 即取证报告定义的冷机窗口形态（首开落在窗口内的
// 观测标记）。
type openSessionAuthorityVerdict struct {
	Requested      string
	TopicID        string
	Filed          bool
	GroupID        string
	GroupMembers   int
	GroupReady     bool
	Authority      string
	AuthorityKind  string // catalog_preferred | meta_flag
	Continued      string
	Redirected     bool
	WindowReady    bool
	LiveController bool
	// tl1415h 刀②：窗口收口读数——点击打开在窗口形态时对目录做的按需
	// reconcile 是否执行/是否失败（超时兜底按既有降级走并落日志）。
	WindowReconciled   bool
	WindowReconcileErr string
}

func (v openSessionAuthorityVerdict) logFields(scope, workspaceRoot string) []any {
	fields := []any{
		"scope", scope,
		"workspaceRoot", workspaceRoot,
		"sessionPath", v.Requested,
		"topicId", v.TopicID,
		"filed", v.Filed,
		"windowReady", v.WindowReady,
		"redirected", v.Redirected,
		"continued", v.Continued,
		"liveController", v.LiveController,
	}
	if v.GroupID != "" {
		fields = append(fields, "groupId", v.GroupID, "groupMembers", v.GroupMembers, "groupReady", v.GroupReady)
	}
	if v.Authority != "" {
		fields = append(fields, "authority", v.Authority, "authorityKind", v.AuthorityKind)
	}
	if v.WindowReconciled {
		fields = append(fields, "windowReconciled", true)
		if v.WindowReconcileErr != "" {
			fields = append(fields, "windowReconcileErr", v.WindowReconcileErr)
		}
	}
	return fields
}



// topicMatchOwnedByOwner 报告一个候选会话文件是否落在注册表唯一归属的
// scope 里（tl1208）。归属为 global 时只认 global 目录候选；归属为项目时
// 认同根项目候选。
func topicMatchOwnedByOwner(match topicSessionMatch, owner topicregistry.Entry) bool {
	if owner.Scope == topicregistry.ScopeGlobal {
		return match.scope != "project"
	}
	return match.scope == "project" && sameProjectRoot(match.workspaceRoot, owner.Root)
}















// openSessionWindowReconcileBudget 是点击打开路径对未就绪目录做按需 reconcile
// 的超时兜底（tl1415h 刀②，取证报告修复建议②）。var 仅为测试可注入；生产代
// 码不得改写。
var openSessionWindowReconcileBudget = 2 * time.Second





// sameOpenWindowDir compares two cleaned directory spellings as the same
// session directory. Windows folds case (the disk real name and the catalog
// spelling legitimately differ — tl1415 四轮取证附记一), other platforms
// compare bytes.
func sameOpenWindowDir(left, right string) bool {
	if left == right {
		return true
	}
	return runtime.GOOS == "windows" && strings.EqualFold(left, right)
}






